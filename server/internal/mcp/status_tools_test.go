package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orbit/internal/pty"
)

func TestReportStatus_ValidatesArgs(t *testing.T) {
	for name, args := range map[string]map[string]interface{}{
		"no state":      {"summary": "listo"},
		"unknown state": {"state": "finished", "summary": "listo"},
		"no summary":    {"state": "done"},
		"blank summary": {"state": "done", "summary": "   "},
	} {
		if _, err := handleReportStatus(args); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// chdirTemp moves the test into a temporary folder holding data/server.config.json for the given
// daemon, which getClientConfig reads first. Go 1.22 has no t.Chdir.
func chdirTemp(t *testing.T, port, token string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(map[string]string{"port": port, "authToken": token})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "server.config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(prev); err != nil {
			t.Errorf("could not go back to %s: %v", prev, err)
		}
	})
	return dir
}

func TestReportStatus_SendsTheTerminalAndFolder(t *testing.T) {
	var got map[string]string
	var auth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agents/reports" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("invalid report: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{
			"sessionId": got["sessionId"], "name": "claude 1", "bubbleId": "brif-reintentos", "state": got["state"], "summary": got["summary"],
		}); err != nil {
			t.Errorf("could not answer the report: %v", err)
		}
	}))
	defer ts.Close()
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := chdirTemp(t, u.Port(), "secret")
	t.Setenv(pty.SessionIDEnv, "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f")

	out, err := handleReportStatus(map[string]interface{}{"state": "Done", "summary": "reintentos listos, PR abierto"})
	if err != nil {
		t.Fatalf("handleReportStatus: %v", err)
	}
	if auth != "Bearer secret" {
		t.Fatalf("the report must carry the daemon's token, got %q", auth)
	}
	if got["state"] != "done" || got["summary"] != "reintentos listos, PR abierto" || got["sessionId"] != "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f" {
		t.Fatalf("unexpected report %v", got)
	}
	if want, _ := filepath.EvalSymlinks(dir); got["cwd"] == "" || !strings.EqualFold(evalOrSelf(got["cwd"]), want) {
		t.Fatalf("the report must carry the MCP server's folder %q, got %q", want, got["cwd"])
	}
	if !strings.Contains(out, "terminó") || !strings.Contains(out, "claude 1 (bubble brif-reintentos)") {
		t.Fatalf("unexpected answer %q", out)
	}
}

func evalOrSelf(p string) string {
	if e, err := filepath.EvalSymlinks(p); err == nil {
		return e
	}
	return p
}

func TestInitialize_AsksForReportsOnlyInsideAnOrbitTerminal(t *testing.T) {
	t.Setenv(pty.SessionIDEnv, "")
	if _, has := initializeResult()["instructions"]; has {
		t.Fatal("outside an Orbit terminal there is no card to report to: no instructions")
	}

	t.Setenv(pty.SessionIDEnv, "3f2c9a1e-0b4d-4e8a-9c6f-1a2b3c4d5e6f")
	result := initializeResult()
	instructions, _ := result["instructions"].(string)
	for _, want := range []string{"report_status", "working", "blocked", "done"} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("the instructions must mention %q, got %q", want, instructions)
		}
	}
	if result["protocolVersion"] != "2024-11-05" || result["serverInfo"] == nil || result["capabilities"] == nil {
		t.Fatalf("the rest of the initialize result must stay as it was, got %v", result)
	}
}
