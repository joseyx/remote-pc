package bubble

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeAllowedAgents(t *testing.T) {
	if got, err := NormalizeAllowedAgents(nil); err != nil || got != nil {
		t.Fatalf("nil input: got (%#v, %v), want (nil, nil)", got, err)
	}

	gotEmpty, err := NormalizeAllowedAgents([]string{})
	if err != nil || gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("empty input: got (%#v, %v), want (non-nil empty slice, nil)", gotEmpty, err)
	}

	got, err := NormalizeAllowedAgents([]string{" AGY ", "claude", "agy"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{AgentClaude, AgentAgy}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	if _, err := NormalizeAllowedAgents([]string{"claude", "unknown"}); err == nil {
		t.Fatalf("expected error for unknown agent, got nil")
	}
}

func TestWorkspaceInfoAgentHelpers(t *testing.T) {
	// Legacy workspace with nil AllowedAgents -> both allowed
	legacy := WorkspaceInfo{ID: "legacy", Name: "Legacy"}
	if want := []string{AgentClaude, AgentAgy}; !reflect.DeepEqual(legacy.EffectiveAllowedAgents(), want) {
		t.Fatalf("legacy EffectiveAllowedAgents: got %v, want %v", legacy.EffectiveAllowedAgents(), want)
	}
	if !legacy.IsAgentAllowed(AgentClaude) || !legacy.IsAgentAllowed(AgentAgy) || !legacy.IsAgentAllowed("shell") {
		t.Fatalf("legacy should allow claude, agy, and shell")
	}
	if legacy.DefaultAgent() != AgentClaude {
		t.Fatalf("legacy DefaultAgent: got %q, want %q", legacy.DefaultAgent(), AgentClaude)
	}

	// Aditum: claude only
	aditum := WorkspaceInfo{ID: "aditum", Name: "Aditum", AllowedAgents: []string{AgentClaude}}
	if !aditum.IsAgentAllowed(AgentClaude) || aditum.IsAgentAllowed(AgentAgy) || !aditum.IsAgentAllowed("shell") {
		t.Fatalf("aditum permissions mismatch")
	}
	if role, err := aditum.ResolveSessionRole(AgentAuto); err != nil || role != AgentClaude {
		t.Fatalf("aditum ResolveSessionRole(agent): got (%q, %v)", role, err)
	}
	if _, err := aditum.ResolveSessionRole(AgentAgy); err == nil {
		t.Fatalf("aditum should reject agy")
	}

	// Brif: agy only
	brif := WorkspaceInfo{ID: "brif", Name: "Brif", AllowedAgents: []string{AgentAgy}}
	if brif.IsAgentAllowed(AgentClaude) || !brif.IsAgentAllowed(AgentAgy) {
		t.Fatalf("brif permissions mismatch")
	}
	if role, err := brif.ResolveSessionRole(AgentAuto); err != nil || role != AgentAgy {
		t.Fatalf("brif ResolveSessionRole(agent): got (%q, %v)", role, err)
	}
	if _, err := brif.ResolveSessionRole(AgentClaude); err == nil {
		t.Fatalf("brif should reject claude")
	}

	// Shell-only workspace: explicit empty slice
	shellOnly := WorkspaceInfo{ID: "ops", Name: "Ops", AllowedAgents: []string{}}
	if len(shellOnly.EffectiveAllowedAgents()) != 0 {
		t.Fatalf("shellOnly EffectiveAllowedAgents should be empty, got %v", shellOnly.EffectiveAllowedAgents())
	}
	if shellOnly.IsAgentAllowed(AgentClaude) || shellOnly.IsAgentAllowed(AgentAgy) {
		t.Fatalf("shellOnly should reject both agents")
	}
	if !shellOnly.IsAgentAllowed("shell") {
		t.Fatalf("shellOnly should allow shell")
	}
	if shellOnly.DefaultAgent() != "" {
		t.Fatalf("shellOnly DefaultAgent should be empty, got %q", shellOnly.DefaultAgent())
	}
	if _, err := shellOnly.ResolveSessionRole(AgentAuto); err == nil {
		t.Fatalf("shellOnly ResolveSessionRole(agent) should error")
	}
}

func TestDetectAgentFromSession(t *testing.T) {
	cases := []struct {
		role string
		cmd  string
		want string
	}{
		{"claude", "powershell.exe", AgentClaude},
		{"agy", "", AgentAgy},
		{"shell", "claude", AgentClaude},
		{"", "claude.exe --resume", AgentClaude},
		{"", `"C:\Program Files\Antigravity\agy.cmd" --help`, AgentAgy},
		{"", "/usr/local/bin/claude --resume", AgentClaude},
		{"shell", "powershell.exe", ""},
		{"server", "npm run dev", ""},
	}
	for _, tc := range cases {
		if got := DetectAgentFromSession(tc.role, tc.cmd); got != tc.want {
			t.Errorf("DetectAgentFromSession(%q, %q) = %q, want %q", tc.role, tc.cmd, got, tc.want)
		}
	}

	if got := DetectAgentFromCommand(`"C:\Program Files\Antigravity\agy.cmd" --help`); got != AgentAgy {
		t.Errorf("DetectAgentFromCommand Windows path = %q, want %q", got, AgentAgy)
	}
	if got := DetectAgentFromCommand("/usr/local/bin/claude --resume"); got != AgentClaude {
		t.Errorf("DetectAgentFromCommand POSIX path = %q, want %q", got, AgentClaude)
	}
	if got := DetectAgentFromCommand("powershell.exe"); got != "" {
		t.Errorf("DetectAgentFromCommand shell = %q, want empty", got)
	}
}

func TestLaunchCommand(t *testing.T) {
	cases := []struct {
		role, cmd, want string
	}{
		{"agy", "agy", AgyCommand},
		{"AGY", " agy ", AgyCommand},
		{"agy", "agy --mode accept-edits", "agy --mode accept-edits"}, // its own flags win
		{"shell", "agy", "agy"},                                       // not an agent terminal
		{"claude", "claude", "claude"},
		{"shell", "powershell.exe", "powershell.exe"},
	}
	for _, tc := range cases {
		if got := LaunchCommand(tc.role, tc.cmd); got != tc.want {
			t.Errorf("LaunchCommand(%q, %q) = %q, want %q", tc.role, tc.cmd, got, tc.want)
		}
	}
	if got := DetectAgentFromCommand(AgyCommand); got != AgentAgy {
		t.Errorf("AgyCommand must still be detected as agy (allowed-agents check), got %q", got)
	}
}

func TestNormalizeSessionRole(t *testing.T) {
	for in, want := range map[string]string{
		"AGY":      AgentAgy,
		" Claude ": AgentClaude,
		"":         "shell",
		"  ":       "shell",
		"server":   "server",
	} {
		if got := NormalizeSessionRole(in); got != want {
			t.Errorf("NormalizeSessionRole(%q) = %q, want %q", in, got, want)
		}
	}
	// A rewritten agy command is only ever stored with the exact role the restore check knows.
	role := NormalizeSessionRole("AGY")
	if role != AgentAgy || LaunchCommand(role, "agy") != AgyCommand {
		t.Errorf("an AGY request must be stored as role %q with %q, got %q", AgentAgy, AgyCommand, role)
	}
}

func TestWorkspaceAllowedAgentsPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	wsDir := filepath.Join(tmpDir, "repo")
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}

	// Seed a legacy workspaces.json without allowedAgents
	legacyJSON := `[{"id":"legacy","name":"Legacy","type":"legacy","basePath":` + mustJSONString(t, wsDir) + `}]`
	if err := os.WriteFile(filepath.Join(tmpDir, "workspaces.json"), []byte(legacyJSON), 0644); err != nil {
		t.Fatalf("write workspaces.json failed: %v", err)
	}

	mgr := NewManager(tmpDir)
	ws, ok := mgr.GetWorkspace("legacy")
	if !ok {
		t.Fatalf("expected legacy workspace")
	}
	if ws.AllowedAgents != nil {
		t.Fatalf("expected nil AllowedAgents for legacy entry, got %#v", ws.AllowedAgents)
	}
	if want := []string{AgentClaude, AgentAgy}; !reflect.DeepEqual(ws.EffectiveAllowedAgents(), want) {
		t.Fatalf("expected both agents by default, got %v", ws.EffectiveAllowedAgents())
	}

	// Reject invalid agent on UpdateWorkspace
	if err := mgr.UpdateWorkspace("legacy", WorkspaceInfo{AllowedAgents: []string{"bogus"}}); err == nil {
		t.Fatalf("expected error on invalid agent")
	}

	// Update to agy-only
	if err := mgr.UpdateWorkspace("legacy", WorkspaceInfo{AllowedAgents: []string{AgentAgy}}); err != nil {
		t.Fatalf("UpdateWorkspace failed: %v", err)
	}

	// Partial update (omitting AllowedAgents) must preserve agy-only
	if err := mgr.UpdateWorkspace("legacy", WorkspaceInfo{Description: "Updated desc"}); err != nil {
		t.Fatalf("partial UpdateWorkspace failed: %v", err)
	}
	ws, _ = mgr.GetWorkspace("legacy")
	if !reflect.DeepEqual(ws.AllowedAgents, []string{AgentAgy}) {
		t.Fatalf("expected AllowedAgents to remain [agy], got %#v", ws.AllowedAgents)
	}

	// Update to explicit empty slice (shell-only) and verify reload preserves it
	if err := mgr.UpdateWorkspace("legacy", WorkspaceInfo{AllowedAgents: []string{}}); err != nil {
		t.Fatalf("UpdateWorkspace empty failed: %v", err)
	}
	reloaded := NewManager(tmpDir)
	wsReloaded, ok := reloaded.GetWorkspace("legacy")
	if !ok {
		t.Fatalf("expected legacy workspace after reload")
	}
	if wsReloaded.AllowedAgents == nil || len(wsReloaded.AllowedAgents) != 0 {
		t.Fatalf("expected non-nil empty AllowedAgents after reload, got %#v", wsReloaded.AllowedAgents)
	}
	if wsReloaded.IsAgentAllowed(AgentClaude) || wsReloaded.IsAgentAllowed(AgentAgy) {
		t.Fatalf("reloaded shell-only workspace should block both agents")
	}

	// AddWorkspace rejects unknown agent
	err := mgr.AddWorkspace(WorkspaceInfo{
		ID:            "bad",
		Name:          "Bad",
		BasePath:      wsDir,
		AllowedAgents: []string{"gemini"},
	})
	if err == nil || !strings.Contains(err.Error(), "no soportado") {
		t.Fatalf("expected unsupported agent error, got %v", err)
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(b)
}
