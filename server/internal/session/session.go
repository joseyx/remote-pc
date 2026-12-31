package session

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"orbit/internal/config"
	"orbit/internal/pty"
	"orbit/internal/vtscreen"
)

const (
	// ActivityWorkingWindow defines how recently a running session must have emitted PTY output
	// to be considered actively working rather than idle.
	ActivityWorkingWindow = 4 * time.Second

	// ResizeEchoPause ends the repaint that answers a resize, which is not the program's output:
	// ConPTY repaints the whole screen on every resize, even to the same size (1-11 ms after it,
	// measured on Windows 11), and a full-screen CLI then redraws itself (Claude Code about 15 ms
	// later). A client resizes a terminal each time it shows it, so counting that output made an
	// idle terminal look busy whenever its bubble was opened. The repaint comes as one burst:
	// output after a pause this long is the program's again.
	ResizeEchoPause = 300 * time.Millisecond
	// ResizeEchoWindow caps how long a burst after a resize is taken as its repaint: a program
	// writing without pause (an agent's spinner) counts again once it lasts longer than this.
	ResizeEchoWindow = time.Second
	// ResizeEchoMax caps how long a run of resizes (each within ResizeEchoWindow of the last, as
	// while a window or a divider is dragged) keeps output from counting. It stays well under
	// ActivityWorkingWindow, so an agent at work never looks silent.
	ResizeEchoMax = 2 * time.Second

	ActivityStateWorking = "working"
	ActivityStateIdle    = "idle"
	ActivityStateExited  = "exited"
)

type SessionInfo struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Cwd           string     `json:"cwd"`
	Command       string     `json:"command"`
	PID           int        `json:"pid"`
	IsRunning     bool       `json:"isRunning"`
	ExitCode      int        `json:"exitCode"`
	CreatedAt     time.Time  `json:"createdAt"`
	BubbleID      string     `json:"bubbleId,omitempty"`
	Role          string     `json:"role,omitempty"` // "claude", "agy", "server", "shell"
	LastOutputAt  *time.Time `json:"lastOutputAt,omitempty"`
	ActivityState string     `json:"activityState"` // "working", "idle", "exited"

	// Agent state (Orbit 2.0), filled in by the API for agent terminals only: the agent CLI (the
	// terminal's role, or the CLI whose hook reports from inside it), one of the agentstate states,
	// since when, the signal that decided it, the tool in use, the dialog it waits at (permission or
	// question), the error a turn ended with and the agent's own summary from report_status, while
	// it counts.
	Agent        string     `json:"agent,omitempty"`
	AgentState   string     `json:"agentState,omitempty"`
	StateSince   *time.Time `json:"stateSince,omitempty"`
	StateReason  string     `json:"stateReason,omitempty"`
	AgentTool    string     `json:"agentTool,omitempty"`
	AgentDialog  string     `json:"agentDialog,omitempty"`
	StateDetail  string     `json:"stateDetail,omitempty"`
	AgentSummary string     `json:"agentSummary,omitempty"`
}

type StoredSession struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Cwd        string    `json:"cwd"`
	Command    string    `json:"command"`
	BubbleID   string    `json:"bubbleId,omitempty"`
	Role       string    `json:"role,omitempty"`
	Cols       uint16    `json:"cols"`
	Rows       uint16    `json:"rows"`
	BufferB64  string    `json:"bufferB64,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	SocketPath string    `json:"socketPath,omitempty"`
	WorkerPID  int       `json:"workerPid,omitempty"`
}

type Session struct {
	ID         string
	Name       string
	Cwd        string
	Command    string
	PID        int
	IsRunning  bool
	ExitCode   int
	CreatedAt  time.Time
	BubbleID   string
	Role       string
	Cols       uint16
	Rows       uint16
	SocketPath string
	WorkerPID  int

	pty pty.PTY

	mu             sync.RWMutex
	buffer         *ringBuffer
	listeners      map[chan []byte]struct{}
	onWrite        func()
	onExit         func() // notified once the process exits
	onActivity     func() // notified on working <-> idle transitions
	lastOutputUnix atomic.Int64
	wasWorking     atomic.Bool
	resizedAt      time.Time // the last resize, guarded by mu (see resizeEcho)
	resizeRunFrom  time.Time // the first resize of the run resizedAt belongs to
	echoAt         time.Time // the last output taken as the repaint, or resizedAt before any

	screenMu sync.Mutex       // guards screen; taken before mu, never while mu is held
	screen   *vtscreen.Screen // what the terminal shows (see screen.go); nil until its first output

	resizeMu sync.Mutex // serializes Resize, so the size recorded, the screen's and the PTY's are one call's; taken before screenMu and mu
}

// ringBuffer stores recent terminal history up to maxSize, plus the terminal modes set by all
// the output it ever received (see modes.go), so a replay of its tail can restore them.
type ringBuffer struct {
	buf     *bytes.Buffer
	maxSize int
	mu      sync.Mutex
	modes   modeTracker
}

func newRingBuffer(maxSize int) *ringBuffer {
	return &ringBuffer{
		buf:     bytes.NewBuffer(make([]byte, 0, maxSize)),
		maxSize: maxSize,
	}
}

func (rb *ringBuffer) Write(p []byte) (int, error) {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	// Track modes on the full chunk, before any of it is trimmed away.
	rb.modes.feed(p)

	origLen := len(p)
	if len(p) > rb.maxSize {
		p = p[len(p)-rb.maxSize:]
	}

	// If buffer exceeds max size, trim old bytes cleanly with headroom at newline boundary
	if rb.buf.Len()+len(p) > rb.maxSize {
		excess := (rb.buf.Len() + len(p)) - rb.maxSize + 4 // Account for \x1b[0m reset sequence
		// Batch trim headroom: trim at least 1/8th of maxSize (min 16KB, max 128KB) so we
		// don't re-trim and re-copy the whole buffer on every single subsequent byte.
		minTrim := rb.maxSize / 8
		if minTrim < 16*1024 {
			minTrim = 16 * 1024
		}
		if minTrim > 128*1024 {
			minTrim = 128 * 1024
		}
		if minTrim > rb.maxSize/2 {
			minTrim = rb.maxSize / 2
		}

		trimTarget := excess
		if trimTarget < minTrim {
			trimTarget = minTrim
		}

		b := rb.buf.Bytes()
		if trimTarget >= len(b) {
			rb.buf.Reset()
		} else {
			// Find first newline at or after trimTarget so we never slice mid-character or mid-escape sequence
			idx := bytes.IndexByte(b[trimTarget:], '\n')
			var remaining []byte
			if idx != -1 && (trimTarget+idx+1) < len(b) {
				remaining = b[trimTarget+idx+1:]
			} else {
				remaining = b[trimTarget:]
			}
			rb.buf.Reset()
			// Reset ANSI attributes so discarded text formatting never bleeds into remaining history
			rb.buf.WriteString("\x1b[0m")
			rb.buf.Write(remaining)
		}
	}
	_, err := rb.buf.Write(p)
	return origLen, err
}

func (rb *ringBuffer) Bytes() []byte {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	res := make([]byte, rb.buf.Len())
	copy(res, rb.buf.Bytes())
	return res
}

// Tail returns the last maxBytes of history (cut at a line boundary, with an attribute reset
// when cut) prefixed with the sequences that restore the terminal modes active right before
// it. Feeding the result to a fresh terminal leaves it in the session's current modes even
// when the sequences that set them were trimmed away; the prefix is a few dozen bytes at most.
func (rb *ringBuffer) Tail(maxBytes int) []byte {
	rb.mu.Lock()
	b := rb.buf.Bytes()
	start := 0
	if len(b) > maxBytes {
		start = len(b) - maxBytes
		idx := bytes.IndexByte(b[start:], '\n')
		if idx != -1 && (start+idx+1) < len(b) {
			start = start + idx + 1
		}
	}
	body := make([]byte, len(b)-start)
	copy(body, b[start:])
	current := rb.modes.snapshot()
	rb.mu.Unlock()

	// Scanning the copy outside the lock keeps readLoop's writes from waiting on it.
	prefix := modeReplayPrefix(current, body)
	if start == 0 && len(prefix) == 0 {
		return body
	}

	res := make([]byte, 0, 4+len(prefix)+len(body))
	if start > 0 {
		res = append(res, "\x1b[0m"...)
	}
	res = append(res, prefix...)
	return append(res, body...)
}

type ClientConnection struct {
	ID          string    `json:"id"`
	SessionID   string    `json:"sessionId"`
	SessionName string    `json:"sessionName"`
	RemoteAddr  string    `json:"remoteAddr"`
	UserAgent   string    `json:"userAgent"`
	ConnectedAt time.Time `json:"connectedAt"`
}

type Manager struct {
	mu           sync.RWMutex
	saveMu       sync.Mutex
	sessions     map[string]*Session
	connections  map[string]*ClientConnection
	maxHistoryKB int
	statePath    string
	dataDir      string
	stopTicker   chan struct{}
	dirty        atomic.Bool

	// onChange is notified after a session is created, renamed, deleted or exits (never on output),
	// so the Cockpit can refresh its terminal list at once. It must not block.
	onChange   atomic.Pointer[func()]
	onActivity atomic.Pointer[func()]
}

func NewManager(maxHistoryKB int, statePath ...string) *Manager {
	sp := "sessions_state.json"
	if len(statePath) > 0 && statePath[0] != "" {
		sp = statePath[0]
	}

	dataDir := filepath.Dir(sp)
	if dataDir == "." || dataDir == "" {
		dataDir = config.GetDataDir()
	}

	m := &Manager{
		sessions:     make(map[string]*Session),
		connections:  make(map[string]*ClientConnection),
		maxHistoryKB: maxHistoryKB,
		statePath:    sp,
		dataDir:      dataDir,
		stopTicker:   make(chan struct{}),
	}

	// Single background ticker: checks working->idle activity transitions every 1s
	// and flushes dirty session state every 30s to eliminate disk thrashing.
	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		ticks := 0
		for {
			select {
			case <-ticker.C:
				ticks++
				m.checkActivityTransitions(time.Now())
				if ticks >= 30 {
					ticks = 0
					if m.dirty.Swap(false) {
						_ = m.SaveState()
					}
				}
			case <-m.stopTicker:
				return
			}
		}
	}()

	return m
}

func (m *Manager) SetDataDir(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dataDir = dir
}

func (m *Manager) runDir() string {
	d := m.dataDir
	if d == "" {
		d = config.GetDataDir()
	}
	rd := filepath.Join(d, "run")
	// If path length would exceed UNIX domain socket limits (104 on macOS, 108 on Linux/Windows),
	// fallback to standard temporary directory which is short (e.g. /tmp/orbit-run or os.TempDir())
	if len(rd)+30 >= 100 {
		if runtime.GOOS != "windows" {
			rd = "/tmp/orbit-run"
		} else {
			rd = filepath.Join(os.TempDir(), "orbit-run")
		}
	}
	_ = os.MkdirAll(rd, 0755)
	return rd
}

func (m *Manager) startPTY(sessionID, command, cwd string, cols, rows uint16) (pty.PTY, string, int, error) {
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 30
	}

	shortID := sessionID
	if len(shortID) > 16 {
		shortID = shortID[:16]
	}
	sockPath := filepath.Join(m.runDir(), fmt.Sprintf("pty-%s.sock", shortID))

	// Try spawning detached PTY worker
	exePath, err := os.Executable()
	if err != nil {
		exePath = os.Args[0]
	}

	canSpawn := false
	if fi, err := os.Stat(exePath); err == nil && !fi.IsDir() {
		base := strings.ToLower(filepath.Base(exePath))
		if !strings.HasSuffix(base, ".test.exe") && !strings.HasSuffix(base, ".test") {
			canSpawn = true
		}
	}

	if canSpawn {
		if spawnErr := pty.SpawnWorker(exePath, sessionID, sockPath, command, cwd, cols, rows); spawnErr == nil {
			// Retry connecting to worker socket (up to 2.5 seconds)
			for i := 0; i < 25; i++ {
				time.Sleep(100 * time.Millisecond)
				if rp, dialErr := pty.DialRemotePTY(sessionID, sockPath, 400*time.Millisecond); dialErr == nil {
					return rp, sockPath, rp.WorkerPID(), nil
				}
			}
			log.Printf("[Session %s] Timeout connecting to PTY worker socket %s, falling back to in-process PTY", sessionID, sockPath)
			_ = os.Remove(sockPath)
		} else {
			log.Printf("[Session %s] Failed to spawn PTY worker: %v, falling back to in-process PTY", sessionID, spawnErr)
		}
	}

	// Fallback to in-process PTY
	p, err := pty.Start(command, cwd, cols, rows)
	if err != nil {
		return nil, "", 0, err
	}
	return p, "", 0, nil
}

func (m *Manager) CreateSession(name, cwd, command string, cols, rows uint16) (*Session, error) {
	return m.CreateBubbleSession(name, cwd, command, "", "shell", cols, rows)
}

func (m *Manager) CreateBubbleSession(name, cwd, command, bubbleID, role string, cols, rows uint16) (*Session, error) {
	if command == "" {
		command = "powershell.exe"
	}
	if name == "" {
		name = "Terminal"
	}
	if role == "" {
		role = "shell"
	}

	sessionID := uuid.New().String()
	p, sockPath, workerPID, err := m.startPTY(sessionID, command, cwd, cols, rows)
	if err != nil {
		return nil, fmt.Errorf("failed to start pty: %w", err)
	}

	s := &Session{
		ID:         sessionID,
		Name:       name,
		Cwd:        cwd,
		Command:    command,
		PID:        p.ProcessID(),
		IsRunning:  true,
		CreatedAt:  time.Now(),
		BubbleID:   bubbleID,
		Role:       role,
		Cols:       cols,
		Rows:       rows,
		SocketPath: sockPath,
		WorkerPID:  workerPID,
		pty:        p,
		buffer:     newRingBuffer(m.maxHistoryKB * 1024),
		listeners:  make(map[chan []byte]struct{}),
		onWrite:    func() { m.dirty.Store(true) },
		onExit:     m.notifyChange,
		onActivity: m.notifyActivity,
	}

	m.mu.Lock()
	m.sessions[s.ID] = s
	m.dirty.Store(true)
	m.mu.Unlock()
	go func() { _ = m.SaveState() }()
	m.notifyChange()

	// Start asynchronous output pump
	go s.readLoop()
	// Start asynchronous process waiter
	go s.waitLoop()

	return s, nil
}

// SetOnChange registers the callback notified when the session list changes.
func (m *Manager) SetOnChange(fn func()) {
	m.onChange.Store(&fn)
}

func (m *Manager) notifyChange() {
	if fn := m.onChange.Load(); fn != nil {
		(*fn)()
	}
}

// SetOnActivity registers the callback notified when a session transitions between working and idle.
func (m *Manager) SetOnActivity(fn func()) {
	m.onActivity.Store(&fn)
}

func (m *Manager) notifyActivity() {
	if fn := m.onActivity.Load(); fn != nil {
		(*fn)()
	}
}

// checkActivityTransitions detects sessions whose recent PTY output window has elapsed
// and notifies listeners once as they settle from working -> idle.
func (m *Manager) checkActivityTransitions(now time.Time) {
	m.mu.RLock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()

	transitioned := false
	for _, s := range sessions {
		last := s.lastOutputUnix.Load()
		if s.wasWorking.Load() && s.ActivityStateAt(now) != ActivityStateWorking {
			if s.wasWorking.CompareAndSwap(true, false) {
				if s.lastOutputUnix.Load() != last {
					// Output arrived during this check, and markOutput did not notify because the
					// session still looked busy: keep it busy so its settling is reported later.
					s.wasWorking.Store(true)
					continue
				}
				transitioned = true
			}
		}
	}
	if transitioned {
		m.notifyActivity()
	}
}

func (m *Manager) RenameSession(id, newName string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("session not found")
	}
	s.mu.Lock()
	s.Name = newName
	s.mu.Unlock()
	m.dirty.Store(true)
	m.mu.Unlock()
	go func() { _ = m.SaveState() }()
	m.notifyChange()
	return nil
}

func (m *Manager) DeleteBubbleSessions(bubbleID string, bubblePath string) {
	m.mu.Lock()
	cleanPath := ""
	if bubblePath != "" {
		cleanPath = strings.ToLower(filepath.Clean(bubblePath))
	}
	for id, s := range m.sessions {
		match := false
		if bubbleID != "" && s.BubbleID == bubbleID {
			match = true
		} else if cleanPath != "" && s.Cwd != "" {
			sCwd := strings.ToLower(filepath.Clean(s.Cwd))
			if sCwd == cleanPath || strings.HasPrefix(sCwd, cleanPath+string(filepath.Separator)) {
				match = true
			}
		}
		if match {
			delete(m.sessions, id)
			_ = s.Close()
		}
	}
	m.dirty.Store(true)
	m.mu.Unlock()
	go func() { _ = m.SaveState() }()
	m.notifyChange()
}

func (m *Manager) CloseAllPTYs() {
	m.closeAllPTYsInternal(true)
}

func (m *Manager) DetachAllPTYs() {
	m.closeAllPTYsInternal(false)
}

func (m *Manager) closeAllPTYsInternal(killWorkers bool) {
	if m.stopTicker != nil {
		select {
		case m.stopTicker <- struct{}{}:
		default:
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if killWorkers {
			_ = s.Close()
		} else {
			_ = s.Detach()
		}
	}
}

// SaveState persists every session's metadata and a bounded history tail to the state file.
func (m *Manager) SaveState() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()

	if m.statePath == "" {
		return nil
	}

	// Snapshot under the manager lock, but do the encoding and disk I/O after releasing it:
	// holding m.mu during WriteFile/Rename (slow on Windows with AV scanning) stalls
	// GetSession/ListSessions/RegisterConnection for every WebSocket and API poll.
	m.mu.RLock()
	list, buffers := m.snapshotLocked()
	m.mu.RUnlock()

	return m.writeState(list, buffers)
}

// snapshotLocked copies the persistable fields and a bounded history tail of every session.
// Caller must hold m.mu (read or write).
func (m *Manager) snapshotLocked() ([]StoredSession, [][]byte) {
	list := make([]StoredSession, 0, len(m.sessions))
	buffers := make([][]byte, 0, len(m.sessions))
	for _, s := range m.sessions {
		s.mu.RLock()
		st := StoredSession{
			ID:         s.ID,
			Name:       s.Name,
			Cwd:        s.Cwd,
			Command:    s.Command,
			BubbleID:   s.BubbleID,
			Role:       s.Role,
			Cols:       s.Cols,
			Rows:       s.Rows,
			CreatedAt:  s.CreatedAt,
			SocketPath: s.SocketPath,
			WorkerPID:  s.WorkerPID,
		}
		s.mu.RUnlock()
		// Limit saved history buffer to 64KB per session to keep JSON agile, lightweight and fast.
		// The ring buffer has its own mutex, so no session lock is needed here.
		buffers = append(buffers, s.buffer.Tail(64*1024))
		list = append(list, st)
	}
	return list, buffers
}

// writeState encodes a snapshot and atomically replaces the state file (temp file + rename).
// It touches no shared state, so it runs without holding m.mu.
func (m *Manager) writeState(list []StoredSession, buffers [][]byte) error {
	for i := range list {
		list[i].BufferB64 = base64.StdEncoding.EncodeToString(buffers[i])
	}

	data, err := json.Marshal(list)
	if err != nil {
		return err
	}

	tmpFile := fmt.Sprintf("%s.%d.tmp", m.statePath, time.Now().UnixNano())
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpFile) }()
	return os.Rename(tmpFile, m.statePath)
}

func (m *Manager) RestoreSessions() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.statePath == "" {
		return nil
	}

	data, err := os.ReadFile(m.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var stored []StoredSession
	if err := json.Unmarshal(data, &stored); err != nil {
		return fmt.Errorf("failed to parse stored sessions: %w", err)
	}

	restoredCount := 0
	for _, st := range stored {
		if st.Cwd != "" {
			if _, statErr := os.Stat(st.Cwd); os.IsNotExist(statErr) {
				log.Printf("[Session Restore] Path '%s' no longer exists, skipping session %s (%s)", st.Cwd, st.ID, st.Name)
				continue
			}
		}

		cols := st.Cols
		if cols == 0 {
			cols = 100
		}
		rows := st.Rows
		if rows == 0 {
			rows = 30
		}
		cmd := st.Command
		if cmd == "" {
			cmd = "powershell.exe"
		}

		// 1. Check if an active PTY worker socket exists from a previous run (Hot update / restart)
		if st.SocketPath != "" {
			if _, statErr := os.Stat(st.SocketPath); statErr == nil {
				if rp, dialErr := pty.DialRemotePTY(st.ID, st.SocketPath, 1*time.Second); dialErr == nil {
					ring := newRingBuffer(m.maxHistoryKB * 1024)
					if len(st.BufferB64) > 0 {
						bufBytes, _ := base64.StdEncoding.DecodeString(st.BufferB64)
						if len(bufBytes) > 0 {
							ring.Write(bufBytes)
						}
					}

					s := &Session{
						ID:         st.ID,
						Name:       st.Name,
						Cwd:        st.Cwd,
						Command:    cmd,
						PID:        rp.ProcessID(),
						IsRunning:  true,
						CreatedAt:  st.CreatedAt,
						BubbleID:   st.BubbleID,
						Role:       st.Role,
						Cols:       cols,
						Rows:       rows,
						SocketPath: st.SocketPath,
						WorkerPID:  rp.WorkerPID(),
						pty:        rp,
						buffer:     ring,
						listeners:  make(map[chan []byte]struct{}),
						onWrite:    func() { m.dirty.Store(true) },
						onExit:     m.notifyChange,
						onActivity: m.notifyActivity,
					}

					m.sessions[s.ID] = s
					s.seedScreen()
					go s.readLoop()
					go s.waitLoop()
					restoredCount++
					log.Printf("[Session Restore] Reconnected to LIVE PTY Worker %s (%s) [PID %d] in %s", s.ID, s.Name, s.PID, s.Cwd)
					continue
				} else {
					log.Printf("[Session Restore] Failed to reconnect to worker at %s: %v", st.SocketPath, dialErr)
				}
				// Stale socket, cleanup
				_ = os.Remove(st.SocketPath)
			}
		}

		// 2. Fallback: Worker is not alive (e.g. system reboot or killed).
		// Start a fresh shell preserving history buffer.
		isAgent := st.Role == "claude" || st.Role == "agy" || cmd == "claude" || cmd == "agy"
		launchCmd := cmd
		if isAgent {
			launchCmd = "powershell.exe"
		}

		p, sockPath, workerPID, err := m.startPTY(st.ID, launchCmd, st.Cwd, cols, rows)
		if err != nil {
			log.Printf("[Session Restore] Could not restart PTY for session %s: %v", st.ID, err)
			continue
		}

		ring := newRingBuffer(m.maxHistoryKB * 1024)
		if len(st.BufferB64) > 0 {
			bufBytes, _ := base64.StdEncoding.DecodeString(st.BufferB64)
			if len(bufBytes) > 0 {
				ring.Write(bufBytes)
			}
		}
		if isAgent {
			ring.Write([]byte("\r\n\x1b[36m--- [Sesión restaurada. Escribe 'claude' para iniciar el agente cuando lo necesites] ---\x1b[0m\r\n"))
		} else {
			ring.Write([]byte("\r\n\x1b[36m--- [Sesión restaurada tras reiniciar Remote PC] ---\x1b[0m\r\n"))
		}

		s := &Session{
			ID:         st.ID,
			Name:       st.Name,
			Cwd:        st.Cwd,
			Command:    cmd,
			PID:        p.ProcessID(),
			IsRunning:  true,
			CreatedAt:  st.CreatedAt,
			BubbleID:   st.BubbleID,
			Role:       st.Role,
			Cols:       cols,
			Rows:       rows,
			SocketPath: sockPath,
			WorkerPID:  workerPID,
			pty:        p,
			buffer:     ring,
			listeners:  make(map[chan []byte]struct{}),
			onWrite:    func() { m.dirty.Store(true) },
			onExit:     m.notifyChange,
			onActivity: m.notifyActivity,
		}

		m.sessions[s.ID] = s
		s.seedScreen()
		go s.readLoop()
		go s.waitLoop()
		restoredCount++
		log.Printf("[Session Restore] Restored session %s (%s) [PID %d] in %s", s.ID, s.Name, s.PID, s.Cwd)
	}

	if restoredCount > 0 {
		log.Printf("[Session Restore] Successfully restored %d active terminal sessions from previous run", restoredCount)
	}
	return nil
}

func (s *Session) readLoop() {
	buf := make([]byte, 4096)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])

			// Append to history buffer
			s.buffer.Write(data)
			s.writeScreen(data)
			if now := time.Now(); !s.resizeEcho(now) {
				s.markOutput(now)
			}
			if s.onWrite != nil {
				s.onWrite()
			}

			// Broadcast to all active listeners (WebSocket connections)
			s.mu.RLock()
			for ch := range s.listeners {
				select {
				case ch <- data:
				default:
					// Avoid blocking if client channel is full
				}
			}
			s.mu.RUnlock()
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				log.Printf("[Session %s] PTY stream reached EOF", s.ID)
			}
			break
		}
	}
}

func (s *Session) waitLoop() {
	code, err := s.pty.Wait()
	s.mu.Lock()
	s.IsRunning = false
	s.ExitCode = code
	s.mu.Unlock()
	s.wasWorking.Store(false)
	if s.onExit != nil {
		s.onExit()
	}

	if err != nil {
		log.Printf("[Session %s] process exited with error: %v", s.ID, err)
	} else {
		log.Printf("[Session %s] process exited with code %d", s.ID, code)
	}
}

// WriteInput forwards user input to the PTY.
// The session lock is only held to read IsRunning: the PTY write itself can block (e.g. a large
// paste while the child isn't draining stdin), and holding s.mu across it would make a pending
// Resize/Subscribe block readLoop's broadcast and ListSessions, freezing the whole API.
// s.pty is immutable after construction and the PTY implementations are safe for concurrent Close.
func (s *Session) WriteInput(data []byte) error {
	s.mu.RLock()
	running := s.IsRunning
	s.mu.RUnlock()
	if !running {
		return errors.New("session is not running")
	}
	_, err := s.pty.Write(data)
	return err
}

// Resize records the new terminal size and applies it to the screen and the PTY. Each client
// resizes the terminal it shows, so two calls can come at once: resizeMu makes each whole, or one
// call could size the screen and the other the PTY last, and the screen would draw the PTY's
// output at the wrong size until the next resize. Neither mu nor screenMu is held across the PTY
// call (see WriteInput): the read loop takes screenMu to draw the repaint the resize causes.
func (s *Session) Resize(cols, rows uint16) error {
	s.resizeMu.Lock()
	defer s.resizeMu.Unlock()
	s.mu.Lock()
	s.Cols = cols
	s.Rows = rows
	running := s.IsRunning
	if running {
		s.noteResize(time.Now()) // before the resize, so its repaint is never read first
	}
	s.mu.Unlock()

	if !running {
		return errors.New("session is not running")
	}
	s.resizeScreen(cols, rows)
	return s.pty.Resize(cols, rows)
}

// noteResize records a resize at now; one within ResizeEchoWindow of the last continues its run.
// s.mu must be held.
func (s *Session) noteResize(now time.Time) {
	if s.resizedAt.IsZero() || now.Sub(s.resizedAt) > ResizeEchoWindow {
		s.resizeRunFrom = now
	}
	s.resizedAt, s.echoAt = now, now
}

// resizeEcho reports whether output read at now is the terminal repainting after a resize rather
// than the program writing, and if so extends the repaint to now. The repaint is the burst that
// follows a resize with no pause longer than ResizeEchoPause, for at most ResizeEchoWindow after
// the last resize and ResizeEchoMax after the first of a run. Output after a pause is the
// program's even within the window, so it still counts as progress (it retires an agent's old
// report, for one). A repaint still reaches the screen and the history; it only does not count
// as activity (LastOutputAt), which every agent state reads.
func (s *Session) resizeEcho(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resizedAt.IsZero() || now.Sub(s.echoAt) > ResizeEchoPause ||
		now.Sub(s.resizedAt) > ResizeEchoWindow || now.Sub(s.resizeRunFrom) > ResizeEchoMax {
		return false
	}
	s.echoAt = now
	return true
}

func (s *Session) GetHistory() []byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.buffer.Bytes()
}

// subscribeReplayMaxBytes caps the history replayed to a newly attached client.
// The browser keeps only a few thousand lines of scrollback, so replaying the full 2 MB ring
// buffer made xterm.js parse megabytes on every terminal switch, delaying the echo of keystrokes.
const subscribeReplayMaxBytes = 512 * 1024

// subscriberChanSize is the number of output chunks buffered per client before chunks are dropped.
const subscriberChanSize = 256

// Subscribe registers a new output listener and returns it with the history to replay first:
// the last subscribeReplayMaxBytes of output, prefixed with the active terminal modes.
func (s *Session) Subscribe() (chan []byte, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ch := make(chan []byte, subscriberChanSize)
	s.listeners[ch] = struct{}{}
	history := s.buffer.Tail(subscribeReplayMaxBytes)
	return ch, history
}

func (s *Session) Unsubscribe(ch chan []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.listeners, ch)
	close(ch)
}

type DetachablePTY interface {
	Detach() error
}

func (s *Session) Detach() error {
	s.mu.Lock()
	s.IsRunning = false
	s.mu.Unlock()

	if dp, ok := s.pty.(DetachablePTY); ok {
		return dp.Detach()
	}
	return s.pty.Close()
}

func (s *Session) Close() error {
	s.mu.Lock()
	s.IsRunning = false
	s.mu.Unlock()

	return s.pty.Close()
}

// markOutput records PTY output activity and notifies once on idle -> working transitions.
func (s *Session) markOutput(now time.Time) {
	s.lastOutputUnix.Store(now.UnixNano())
	if !s.wasWorking.Swap(true) && s.onActivity != nil {
		s.onActivity()
	}
}

// ActivityStateAt reports whether the session is actively emitting output ("working"),
// waiting/quiet ("idle"), or stopped ("exited") at the given timestamp.
func (s *Session) ActivityStateAt(now time.Time) string {
	s.mu.RLock()
	running := s.IsRunning
	s.mu.RUnlock()
	if !running {
		return ActivityStateExited
	}
	last := s.lastOutputUnix.Load()
	if last > 0 && now.Sub(time.Unix(0, last)) <= ActivityWorkingWindow {
		return ActivityStateWorking
	}
	return ActivityStateIdle
}

// CleanTailLines strips ANSI escape sequences and returns up to maxLines non-empty
// trailing lines from a terminal history snippet.
func CleanTailLines(raw []byte, maxLines int) []string {
	if len(raw) == 0 || maxLines <= 0 {
		return nil
	}
	cleaned := stripANSI(raw)
	rawLines := strings.Split(cleaned, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		// A CRLF line ending (ConPTY writes them) is not an overwrite: drop it first.
		line = strings.TrimSuffix(line, "\r")
		// Handle carriage return overwrites on a single terminal line (e.g. spinners/progress)
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

func stripANSI(b []byte) string {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == 0x1b {
			if i+1 >= len(b) {
				break
			}
			next := b[i+1]
			switch next {
			case '[': // CSI sequence: ESC [ ... final byte 0x40..0x7E
				i += 2
				for i < len(b) && (b[i] < 0x40 || b[i] > 0x7e) {
					i++
				}
			case ']': // OSC sequence: ESC ] ... BEL or ST (ESC \)
				i += 2
				for i < len(b) {
					if b[i] == 0x07 {
						break
					}
					if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
						i++
						break
					}
					i++
				}
			default: // ESC, any intermediate bytes (0x20..0x2F, e.g. the "(" of ESC ( B), final byte
				i++
				for i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f {
					i++
				}
			}
			continue
		}
		if b[i] < 0x20 && b[i] != '\n' && b[i] != '\r' && b[i] != '\t' {
			continue
		}
		out = append(out, b[i])
	}
	return string(out)
}

func (s *Session) ToInfo() *SessionInfo {
	now := time.Now()
	s.mu.RLock()
	info := &SessionInfo{
		ID:        s.ID,
		Name:      s.Name,
		Cwd:       s.Cwd,
		Command:   s.Command,
		PID:       s.PID,
		IsRunning: s.IsRunning,
		ExitCode:  s.ExitCode,
		CreatedAt: s.CreatedAt,
		BubbleID:  s.BubbleID,
		Role:      s.Role,
	}
	s.mu.RUnlock()

	last := s.lastOutputUnix.Load()
	if last > 0 {
		t := time.Unix(0, last)
		info.LastOutputAt = &t
	}
	if !info.IsRunning {
		info.ActivityState = ActivityStateExited
	} else if last > 0 && now.Sub(time.Unix(0, last)) <= ActivityWorkingWindow {
		info.ActivityState = ActivityStateWorking
	} else {
		info.ActivityState = ActivityStateIdle
	}
	return info
}

func (m *Manager) GetSession(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

func (m *Manager) ListSessions() []*SessionInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	res := make([]*SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		res = append(res, s.ToInfo())
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].CreatedAt.Equal(res[j].CreatedAt) {
			return res[i].ID < res[j].ID
		}
		return res[i].CreatedAt.Before(res[j].CreatedAt)
	})
	return res
}

func (m *Manager) DeleteSession(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("session not found")
	}
	delete(m.sessions, id)
	m.dirty.Store(true)
	m.mu.Unlock()
	go func() { _ = m.SaveState() }()
	m.notifyChange()

	return s.Close()
}

func (m *Manager) RegisterConnection(conn *ClientConnection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connections[conn.ID] = conn
}

func (m *Manager) UnregisterConnection(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.connections, id)
}

func (m *Manager) ListConnections() []*ClientConnection {
	m.mu.RLock()
	defer m.mu.RUnlock()

	res := make([]*ClientConnection, 0, len(m.connections))
	for _, c := range m.connections {
		res = append(res, c)
	}
	return res
}
