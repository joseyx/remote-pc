// Package agenthook connects the hooks of AI agent CLIs to Orbit. An agent CLI runs `orbit hook
// <agent>` on each hook event with a JSON payload on stdin; this package turns that payload into an
// Event, sends it to the running daemon and prints the answer the CLI expects. It also installs
// Orbit's hook in the CLI's global hooks file.
//
// A hook must never change what the agent does: it answers with a pass-through decision, returns
// quickly, never starts the daemon and always exits 0, even when the daemon is down.
package agenthook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The agent CLIs whose hooks Orbit reads.
const (
	AgentAgy    = "agy"    // Antigravity CLI, the agent Brif bubbles run
	AgentClaude = "claude" // Claude Code, the agent Aditum bubbles run
)

const (
	// maxPayload bounds what is read from stdin. PostToolUse carries the whole tool result, which
	// Orbit never keeps, so a larger payload is cut and simply fails to parse.
	maxPayload = 8 << 20
	// maxText bounds the free-text fields kept from a payload (error messages, tool call IDs).
	maxText = 500
	// sendTimeout keeps a hook fast when the daemon is slow; a refused connection fails at once.
	sendTimeout = 1500 * time.Millisecond
)

// Event is one hook event from an agent CLI, reduced to the metadata Orbit needs to follow the
// agent's state. Tool arguments and results are left out on purpose: they can be large and can
// hold file contents or secrets.
type Event struct {
	Agent              string    `json:"agent"`
	Event              string    `json:"event"`
	ConversationID     string    `json:"conversationId"`
	SessionID          string    `json:"sessionId,omitempty"` // the Orbit terminal the CLI runs in, if any
	RootConversationID string    `json:"rootConversationId,omitempty"`
	Cwd                string    `json:"cwd,omitempty"`
	WorkspacePaths     []string  `json:"workspacePaths,omitempty"`
	TranscriptPath     string    `json:"transcriptPath,omitempty"`
	Tool               string    `json:"tool,omitempty"`
	ToolCallID         string    `json:"toolCallId,omitempty"`
	TerminationReason  string    `json:"terminationReason,omitempty"`
	FullyIdle          *bool     `json:"fullyIdle,omitempty"`
	Error              string    `json:"error,omitempty"`
	NotificationType   string    `json:"notificationType,omitempty"` // Claude Code's Notification kind, such as permission_prompt
	Source             string    `json:"source,omitempty"`           // why a Claude Code session started: startup, resume, clear or compact
	At                 time.Time `json:"at"`
}

// agyPayload mirrors the fields Orbit keeps from an Antigravity CLI hook payload (camelCase, as
// documented at https://antigravity.google/docs/hooks?tab=cli).
type agyPayload struct {
	HookEventName      string   `json:"hookEventName"`
	ConversationID     string   `json:"conversationId"`
	RootConversationID string   `json:"rootConversationId"`
	Cwd                string   `json:"cwd"`
	WorkspacePaths     []string `json:"workspacePaths"`
	TranscriptPath     string   `json:"transcriptPath"`
	ToolCall           *struct {
		ID   json.RawMessage `json:"id"`
		Name string          `json:"name"`
	} `json:"toolCall"`
	TerminationReason string          `json:"terminationReason"`
	FullyIdle         *bool           `json:"fullyIdle"`
	Error             json.RawMessage `json:"error"`
}

// ParseAgy turns an Antigravity CLI hook payload into an Event stamped with now.
func ParseAgy(raw []byte, now time.Time) (Event, error) {
	var p agyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Event{}, fmt.Errorf("payload de hook inválido: %w", err)
	}
	if strings.TrimSpace(p.HookEventName) == "" {
		return Event{}, errors.New("el payload no trae hookEventName")
	}
	ev := Event{
		Agent:              AgentAgy,
		Event:              p.HookEventName,
		ConversationID:     p.ConversationID,
		RootConversationID: p.RootConversationID,
		Cwd:                p.Cwd,
		WorkspacePaths:     p.WorkspacePaths,
		TranscriptPath:     p.TranscriptPath,
		TerminationReason:  p.TerminationReason,
		FullyIdle:          p.FullyIdle,
		Error:              rawText(p.Error),
		At:                 now,
	}
	if p.ToolCall != nil {
		ev.Tool = p.ToolCall.Name
		ev.ToolCallID = rawText(p.ToolCall.ID)
	}
	return ev, nil
}

// claudePayload mirrors the fields Orbit keeps from a Claude Code hook payload (snake_case, as
// documented at https://code.claude.com/docs/en/hooks). tool_input, tool_response, prompt and
// last_assistant_message are left out on purpose.
type claudePayload struct {
	HookEventName    string          `json:"hook_event_name"`
	SessionID        string          `json:"session_id"`
	Cwd              string          `json:"cwd"`
	TranscriptPath   string          `json:"transcript_path"`
	ToolName         string          `json:"tool_name"`
	ToolUseID        string          `json:"tool_use_id"`
	NotificationType string          `json:"notification_type"`
	Source           string          `json:"source"`
	Reason           string          `json:"reason"`
	Error            json.RawMessage `json:"error"`
}

// ParseClaude turns a Claude Code hook payload into an Event stamped with now. Claude's session ID
// plays the part of agy's conversation ID.
func ParseClaude(raw []byte, now time.Time) (Event, error) {
	var p claudePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Event{}, fmt.Errorf("payload de hook inválido: %w", err)
	}
	if strings.TrimSpace(p.HookEventName) == "" {
		return Event{}, errors.New("el payload no trae hook_event_name")
	}
	return Event{
		Agent:             AgentClaude,
		Event:             p.HookEventName,
		ConversationID:    p.SessionID,
		Cwd:               p.Cwd,
		TranscriptPath:    p.TranscriptPath,
		Tool:              p.ToolName,
		ToolCallID:        clip(p.ToolUseID),
		NotificationType:  p.NotificationType,
		Source:            p.Source,
		TerminationReason: clip(p.Reason),
		Error:             rawText(p.Error),
		At:                now,
	}, nil
}

func clip(s string) string {
	if len(s) > maxText {
		return s[:maxText]
	}
	return s
}

// rawText renders a JSON value of unknown type as short text: a string unquoted, null or nothing
// as "", anything else as its JSON.
func rawText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	text := string(trimmed)
	if json.Unmarshal(trimmed, &s) == nil {
		text = s
	}
	if len(text) > maxText {
		text = text[:maxText]
	}
	return text
}

// cleanSessionID keeps an Orbit terminal ID (a UUID) as it is and drops anything else, so a stray
// environment value never reaches the daemon.
func cleanSessionID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 64 {
		return ""
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	return id
}

// Response is what the hook prints to stdout so the CLI carries on as if no hook ran.
//
// Antigravity CLI: an empty object is a pass-through for PreToolUse (the normal permission prompt
// still appears, checked with agy 1.6.5), PostToolUse and SessionStart. Stop documents its decision
// as required, and any value except "continue" lets the agent stop.
//
// Claude Code: nothing at all. An exit 0 with empty stdout is "no decision" for every event, while
// text printed for UserPromptSubmit or SessionStart would be added to the agent's context.
func Response(agent, event string) []byte {
	if agent == AgentClaude {
		return nil
	}
	if event == "Stop" {
		return []byte(`{"decision":"stop"}`)
	}
	return []byte(`{}`)
}

// Send posts ev to the daemon at baseURL (for example http://127.0.0.1:8080). It never retries and
// never starts the daemon.
func Send(ctx context.Context, client *http.Client, baseURL, token string, ev Event) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/api/agents/hook-events", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("el daemon respondió HTTP %d", resp.StatusCode)
	}
	return nil
}

// Run handles one hook call: it reads the payload from stdin, sends the event to the daemon and
// always writes the pass-through response to stdout. sessionID names the Orbit terminal the CLI
// runs in ("" outside Orbit), so the daemon can tie the event to that terminal. The returned error
// is only worth logging; the caller must still exit 0.
func Run(agent, sessionID string, stdin io.Reader, stdout io.Writer, baseURL, token string, now time.Time) error {
	raw, readErr := io.ReadAll(io.LimitReader(stdin, maxPayload))
	// Drain anything past the limit so the CLI never blocks writing a payload Orbit stopped reading.
	_, _ = io.Copy(io.Discard, stdin)
	var (
		ev  Event
		err error
	)
	switch agent {
	case AgentAgy:
		ev, err = ParseAgy(raw, now)
	case AgentClaude:
		ev, err = ParseClaude(raw, now)
	default:
		err = fmt.Errorf("agente de hook desconocido: %q (válidos: %s, %s)", agent, AgentAgy, AgentClaude)
	}
	if out := Response(agent, ev.Event); len(out) > 0 {
		_, _ = stdout.Write(out)
	}
	if readErr != nil {
		return readErr
	}
	if err != nil {
		return err
	}
	ev.SessionID = cleanSessionID(sessionID)
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	return Send(ctx, &http.Client{Timeout: sendTimeout}, baseURL, token, ev)
}
