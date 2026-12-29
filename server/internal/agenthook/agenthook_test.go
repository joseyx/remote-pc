package agenthook

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)

// Payloads shaped like the examples at https://antigravity.google/docs/hooks?tab=cli.
const agyPreToolUse = `{
  "hookEventName": "PreToolUse",
  "conversationId": "c5ba93f6-91ae-4759-81fe-c6c1c84dc2c8",
  "rootConversationId": "c5ba93f6-91ae-4759-81fe-c6c1c84dc2c8",
  "cwd": "C:\\work\\brif-fix-login",
  "workspacePaths": ["C:\\work\\brif-fix-login"],
  "transcriptPath": "C:\\Users\\me\\.gemini\\antigravity-cli\\brain\\c5ba\\.system_generated\\logs\\transcript.jsonl",
  "modelName": "gemini",
  "lastUserInput": "fix the login bug",
  "stepIdx": 4,
  "toolCall": {"id": 17, "name": "run_command", "args": {"CommandLine": "npm test", "secret": "do-not-keep"}}
}`

const agyStop = `{
  "hookEventName": "Stop",
  "conversationId": "c5ba",
  "cwd": "C:\\work\\brif-fix-login",
  "executionNum": 2,
  "terminationReason": "NO_TOOL_CALL",
  "fullyIdle": true,
  "continuationActive": false,
  "error": null
}`

func TestParseAgy_KeepsMetadataAndDropsToolArgs(t *testing.T) {
	ev, err := ParseAgy([]byte(agyPreToolUse), testNow)
	if err != nil {
		t.Fatalf("ParseAgy: %v", err)
	}
	if ev.Agent != AgentAgy || ev.Event != "PreToolUse" || ev.Tool != "run_command" || ev.ToolCallID != "17" {
		t.Fatalf("unexpected event: %+v", ev)
	}
	if ev.Cwd != `C:\work\brif-fix-login` || len(ev.WorkspacePaths) != 1 || !ev.At.Equal(testNow) {
		t.Fatalf("unexpected cwd/workspaces/time: %+v", ev)
	}
	out, _ := json.Marshal(ev)
	for _, leaked := range []string{"do-not-keep", "npm test", "fix the login bug"} {
		if strings.Contains(string(out), leaked) {
			t.Fatalf("event must not carry tool args or user input, found %q in %s", leaked, out)
		}
	}
}

func TestParseAgy_Stop(t *testing.T) {
	ev, err := ParseAgy([]byte(agyStop), testNow)
	if err != nil {
		t.Fatalf("ParseAgy: %v", err)
	}
	if ev.TerminationReason != "NO_TOOL_CALL" || ev.FullyIdle == nil || !*ev.FullyIdle || ev.Error != "" {
		t.Fatalf("unexpected stop event: %+v", ev)
	}
}

func TestParseAgy_RejectsBadPayloads(t *testing.T) {
	for _, raw := range []string{``, `not json`, `{"conversationId":"x"}`} {
		if _, err := ParseAgy([]byte(raw), testNow); err == nil {
			t.Fatalf("expected an error for %q", raw)
		}
	}
}

func TestRawText(t *testing.T) {
	cases := map[string]string{``: "", `null`: "", `"boom"`: "boom", `42`: "42", `{"code":1}`: `{"code":1}`}
	for in, want := range cases {
		if got := rawText(json.RawMessage(in)); got != want {
			t.Fatalf("rawText(%s) = %q, want %q", in, got, want)
		}
	}
	if got := rawText(json.RawMessage(`"` + strings.Repeat("x", 2000) + `"`)); len(got) != maxText {
		t.Fatalf("long text should be cut to %d, got %d", maxText, len(got))
	}
}

func TestResponse_IsPassThrough(t *testing.T) {
	if got := string(Response(AgentAgy, "PreToolUse")); got != `{}` {
		t.Fatalf("PreToolUse must answer {} (no decision = normal permission flow), got %s", got)
	}
	var stop struct{ Decision string }
	if err := json.Unmarshal(Response(AgentAgy, "Stop"), &stop); err != nil || stop.Decision == "" || stop.Decision == "continue" {
		t.Fatalf("Stop must let the agent stop with a decision other than continue, got %s", Response(AgentAgy, "Stop"))
	}
	// Claude Code: printed text would become context (UserPromptSubmit, SessionStart) or a decision.
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "Stop"} {
		if got := Response(AgentClaude, ev); len(got) != 0 {
			t.Fatalf("claude %s must print nothing, got %q", ev, got)
		}
	}
}

// Payloads shaped like the examples at https://code.claude.com/docs/en/hooks.
const claudePreToolUse = `{
  "session_id": "abc123",
  "transcript_path": "C:\\Users\\me\\.claude\\projects\\aditum\\abc123.jsonl",
  "cwd": "C:\\work\\aditum-tar-1150",
  "permission_mode": "default",
  "hook_event_name": "PreToolUse",
  "tool_name": "Bash",
  "tool_input": {"command": "rm -rf build", "secret": "do-not-keep"},
  "tool_use_id": "toolu_01ABC"
}`

const claudeNotification = `{
  "session_id": "abc123",
  "cwd": "C:\\work\\aditum-tar-1150",
  "hook_event_name": "Notification",
  "message": "Claude needs your permission to use Bash",
  "notification_type": "permission_prompt"
}`

func TestParseClaude(t *testing.T) {
	ev, err := ParseClaude([]byte(claudePreToolUse), testNow)
	if err != nil {
		t.Fatalf("ParseClaude: %v", err)
	}
	if ev.Agent != AgentClaude || ev.Event != "PreToolUse" || ev.ConversationID != "abc123" || ev.Tool != "Bash" ||
		ev.ToolCallID != "toolu_01ABC" || ev.Cwd != `C:\work\aditum-tar-1150` || !ev.At.Equal(testNow) {
		t.Fatalf("unexpected event %+v", ev)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "do-not-keep") || strings.Contains(string(b), "rm -rf") {
		t.Fatalf("tool input must never be kept: %s", b)
	}
	ev, err = ParseClaude([]byte(claudeNotification), testNow)
	if err != nil || ev.Event != "Notification" || ev.NotificationType != "permission_prompt" {
		t.Fatalf("notification: %+v, %v", ev, err)
	}
	ev, err = ParseClaude([]byte(`{"session_id":"s","hook_event_name":"StopFailure","error":{"type":"rate_limit"}}`), testNow)
	if err != nil || ev.Error != `{"type":"rate_limit"}` {
		t.Fatalf("an error of any JSON type is kept as text: %+v, %v", ev, err)
	}
	if _, err := ParseClaude([]byte(`{"session_id":"s"}`), testNow); err == nil {
		t.Fatal("a payload without hook_event_name must be rejected")
	}
}

func TestRun_ClaudePrintsNothing(t *testing.T) {
	var got Event
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("the daemon got an invalid event: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	var stdout bytes.Buffer
	if err := Run(AgentClaude, "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f", strings.NewReader(claudeNotification), &stdout, ts.URL, "", testNow); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing", stdout.String())
	}
	if got.Agent != AgentClaude || got.NotificationType != "permission_prompt" || got.SessionID != "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f" {
		t.Fatalf("daemon got %+v", got)
	}
	stdout.Reset()
	if err := Run(AgentClaude, "", strings.NewReader("garbage"), &stdout, "http://127.0.0.1:1", "", testNow); err == nil || stdout.Len() != 0 {
		t.Fatalf("bad payload: err=%v stdout=%q", err, stdout.String())
	}
}

func TestRun_SendsEventWithTokenAndAnswers(t *testing.T) {
	var got Event
	var auth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agents/hook-events" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	var stdout bytes.Buffer
	if err := Run(AgentAgy, "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f", strings.NewReader(agyPreToolUse), &stdout, ts.URL, "secret", testNow); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stdout.String() != `{}` {
		t.Fatalf("stdout = %q, want {}", stdout.String())
	}
	if auth != "Bearer secret" || got.Event != "PreToolUse" || got.Tool != "run_command" {
		t.Fatalf("daemon got auth=%q event=%+v", auth, got)
	}
	if got.SessionID != "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f" {
		t.Fatalf("the event must name the terminal, got %q", got.SessionID)
	}
}

func TestCleanSessionID(t *testing.T) {
	for in, want := range map[string]string{
		"3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f":   "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f",
		" 3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f ": "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f",
		"":                                       "",
		"../../etc":                              "",
		"a b":                                    "",
		strings.Repeat("a", 65):                  "",
	} {
		if got := cleanSessionID(in); got != want {
			t.Errorf("cleanSessionID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRun_AnswersEvenWhenDaemonIsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there any more

	var stdout bytes.Buffer
	start := time.Now()
	err = Run(AgentAgy, "", strings.NewReader(agyStop), &stdout, "http://"+addr, "", testNow)
	if err == nil {
		t.Fatal("expected a connection error")
	}
	if !strings.Contains(stdout.String(), `"decision"`) {
		t.Fatalf("Stop must still be answered when the daemon is down, got %q", stdout.String())
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("a refused connection must not slow the hook down (took %v)", time.Since(start))
	}
}

func TestRun_UnknownAgentAndBadPayloadStillAnswer(t *testing.T) {
	var stdout bytes.Buffer
	if err := Run("unknown", "", strings.NewReader(agyStop), &stdout, "http://127.0.0.1:1", "", testNow); err == nil || stdout.String() != `{}` {
		t.Fatalf("unknown agent: err=%v stdout=%q", err, stdout.String())
	}
	stdout.Reset()
	if err := Run(AgentAgy, "", strings.NewReader("garbage"), &stdout, "http://127.0.0.1:1", "", testNow); err == nil || stdout.String() != `{}` {
		t.Fatalf("bad payload: err=%v stdout=%q", err, stdout.String())
	}
}

func TestRun_DrainsOversizedPayload(t *testing.T) {
	big := io.MultiReader(strings.NewReader(`{"hookEventName":"PostToolUse","result":"`), strings.NewReader(strings.Repeat("x", maxPayload+1024)))
	counting := &countingReader{r: big}
	var stdout bytes.Buffer
	_ = Run(AgentAgy, "", counting, &stdout, "http://127.0.0.1:1", "", testNow)
	if counting.n < maxPayload+1024 {
		t.Fatalf("stdin must be read to the end, read %d bytes", counting.n)
	}
	if stdout.String() != `{}` {
		t.Fatalf("stdout = %q, want {}", stdout.String())
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}
