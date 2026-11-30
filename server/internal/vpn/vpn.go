package vpn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// pipeWaitDelay bounds how long a finished windscribe-cli may keep its output pipe open (through a
// child process) before the output read so far is returned.
const pipeWaitDelay = 500 * time.Millisecond

type Status struct {
	Installed bool   `json:"installed"`
	Connected bool   `json:"connected"`
	State     string `json:"state"` // "Connected", "Disconnected", "Connecting", "Disconnecting", "Error"
	Location  string `json:"location"`
	IP        string `json:"ip"`
	Protocol  string `json:"protocol"`
	Firewall  string `json:"firewall"`
	Error     string `json:"error,omitempty"`
}

type ConnectOptions struct {
	Location string `json:"location,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Port     string `json:"port,omitempty"`
}

type LocationItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
}

type ProtocolItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Ports       []string `json:"ports"`
}

type VpnOptions struct {
	Locations []LocationItem `json:"locations"`
	Protocols []ProtocolItem `json:"protocols"`
}

var AvailableLocations = []LocationItem{
	{ID: "best", Name: "Best Location (Auto)", Group: "Auto"},
	{ID: "Miami", Name: "Miami, FL", Group: "US East"},
	{ID: "New York", Name: "New York, NY", Group: "US East"},
	{ID: "Atlanta", Name: "Atlanta, GA", Group: "US East"},
	{ID: "Dallas", Name: "Dallas, TX", Group: "US Central"},
	{ID: "Chicago", Name: "Chicago, IL", Group: "US Central"},
	{ID: "Los Angeles", Name: "Los Angeles, CA", Group: "US West"},
	{ID: "Seattle", Name: "Seattle, WA", Group: "US West"},
	{ID: "Toronto", Name: "Toronto", Group: "Canada"},
	{ID: "London", Name: "London", Group: "Europe"},
	{ID: "Frankfurt", Name: "Frankfurt", Group: "Europe"},
	{ID: "Paris", Name: "Paris", Group: "Europe"},
	{ID: "Amsterdam", Name: "Amsterdam", Group: "Europe"},
	{ID: "Zurich", Name: "Zurich", Group: "Europe"},
	{ID: "Tokyo", Name: "Tokyo", Group: "Asia"},
}

var AvailableProtocols = []ProtocolItem{
	{ID: "wireguard", Name: "WireGuard", Description: "Fastest, lowest latency (Recommended)", Ports: []string{"443", "80", "53", "1194", "65142"}},
	{ID: "stealth", Name: "Stealth", Description: "Obfuscated TLS / Anti-DPI (Bypasses geo-blocks)", Ports: []string{"443", "8080", "8443"}},
	{ID: "udp", Name: "OpenVPN UDP", Description: "Standard OpenVPN protocol", Ports: []string{"443", "80", "53", "1194"}},
	{ID: "tcp", Name: "OpenVPN TCP", Description: "Reliable over restricted networks", Ports: []string{"443", "80", "53"}},
	{ID: "wstunnel", Name: "WSTunnel", Description: "WebSocket tunnel encapsulation", Ports: []string{"443", "8080"}},
	{ID: "ikev2", Name: "IKEv2", Description: "Fast reconnection", Ports: []string{"500"}},
}

// statusTTL is how long Status serves the cached result before asking the CLI again.
const statusTTL = 25 * time.Second

// statusTimeout bounds one "windscribe-cli status" run.
const statusTimeout = 2 * time.Second

type Manager struct {
	mu         sync.RWMutex
	cliPath    string
	lastStatus Status
	lastFetch  time.Time
	isBusy     bool

	// refreshMu lets one "status" run at a time. It runs without holding mu, so readers of the
	// cached status never wait for the CLI.
	refreshMu sync.Mutex
}

func NewManager() *Manager {
	cli := findWindscribeCLI()
	m := &Manager{
		cliPath: cli,
	}
	m.Refresh()
	return m
}

func findWindscribeCLI() string {
	candidates := []string{
		`C:\Program Files\Windscribe\windscribe-cli.exe`,
		`C:\Program Files (x86)\Windscribe\windscribe-cli.exe`,
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}

	if p, err := exec.LookPath("windscribe-cli.exe"); err == nil {
		return p
	}
	if p, err := exec.LookPath("windscribe-cli"); err == nil {
		return p
	}

	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		p := filepath.Join(localApp, "Programs", "Windscribe", "windscribe-cli.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	return ""
}

// runCLI runs path with args and returns everything it wrote to stdout. A command killed at the
// timeout is reported as an error (never as an empty, successful output). If the command exits but
// a child process keeps the output pipe open, the output read within pipeWaitDelay is returned
// without error.
func runCLI(path string, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = pipeWaitDelay
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it finished; only its pipe outlived it
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, fmt.Errorf("windscribe-cli %s no respondió en %s", strings.Join(args, " "), timeout)
	}
	return out, err
}

// Status returns the cached status, asking the CLI again once it is older than statusTTL or while
// a connect or disconnect is running.
func (m *Manager) Status() Status {
	if st, ok := m.cached(); ok {
		return st
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if st, ok := m.cached(); ok { // refreshed while this call waited
		return st
	}
	return m.refreshLocked()
}

// Refresh asks the CLI for the status now.
func (m *Manager) Refresh() Status {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	return m.refreshLocked()
}

func (m *Manager) cached() (Status, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.lastFetch.IsZero() && time.Since(m.lastFetch) < statusTTL && !m.isBusy {
		return m.lastStatus, true
	}
	return Status{}, false
}

// cli returns the CLI path, looking for it again if it was not installed before.
func (m *Manager) cli() string {
	m.mu.RLock()
	p := m.cliPath
	m.mu.RUnlock()
	if p != "" {
		return p
	}
	if p = findWindscribeCLI(); p != "" {
		m.mu.Lock()
		m.cliPath = p
		m.mu.Unlock()
	}
	return p
}

func (m *Manager) store(st Status) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastStatus = st
	m.lastFetch = time.Now()
	return st
}

// refreshLocked runs "windscribe-cli status" and stores the result. The caller holds refreshMu.
func (m *Manager) refreshLocked() Status {
	cli := m.cli()
	if cli == "" {
		return m.store(Status{Installed: false, State: "Not Installed"})
	}

	out, err := runCLI(cli, statusTimeout, "status")
	st, sawConnection := parseStatus(out)
	if err != nil && !sawConnection {
		m.mu.RLock()
		busy, last := m.isBusy, m.lastStatus
		m.mu.RUnlock()
		if busy {
			return last // keep "Connecting"/"Disconnecting" while the change is running
		}
		st = Status{Installed: true, State: "Error", Error: cliError(err, out)}
	}
	return m.store(st)
}

func (m *Manager) GetOptions() VpnOptions {
	return VpnOptions{
		Locations: AvailableLocations,
		Protocols: AvailableProtocols,
	}
}

func (m *Manager) Connect(opts ...ConnectOptions) (Status, error) {
	m.mu.Lock()
	if m.cliPath == "" {
		m.mu.Unlock()
		return Status{Installed: false}, exec.ErrNotFound
	}
	cli := m.cliPath
	m.isBusy = true
	m.lastStatus.State = "Connecting"
	current := m.lastStatus
	m.mu.Unlock()

	var opt ConnectOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	go func() {
		defer func() {
			m.mu.Lock()
			m.isBusy = false
			m.mu.Unlock()
			m.Refresh()
		}()

		args := []string{"connect", "-n"}
		loc := strings.TrimSpace(opt.Location)
		if loc != "" {
			args = append(args, loc)
		}
		proto := strings.ToLower(strings.TrimSpace(opt.Protocol))
		if proto != "" {
			port := strings.TrimSpace(opt.Port)
			if port != "" {
				proto += ":" + port
			}
			args = append(args, proto)
		}

		// Run non-blocking connect (returns almost immediately with -n)
		_, _ = runCLI(cli, 10*time.Second, args...)
	}()

	return current, nil
}

func (m *Manager) Disconnect() (Status, error) {
	m.mu.Lock()
	if m.cliPath == "" {
		m.mu.Unlock()
		return Status{Installed: false}, exec.ErrNotFound
	}
	cli := m.cliPath
	m.isBusy = true
	m.lastStatus.State = "Disconnecting"
	current := m.lastStatus
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.isBusy = false
			m.mu.Unlock()
			m.Refresh()
		}()

		_, _ = runCLI(cli, 10*time.Second, "disconnect")
	}()

	return current, nil
}
