package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"orbit/internal/agenthook"
	"orbit/internal/config"
)

func TestRunDiagnostics(t *testing.T) {
	cfg := &config.Config{
		Port:    "8080",
		DataDir: t.TempDir(),
	}

	report := RunDiagnostics(cfg, "1.0.0")
	if report == nil {
		t.Fatal("expected non-nil report")
	}

	if len(report.Items) < 8 {
		t.Errorf("expected at least 8 diagnostic items, got %d", len(report.Items))
	}

	total := report.Passed + report.Warnings + report.Errors
	if total != len(report.Items) {
		t.Errorf("sum of statuses (%d) != total items (%d)", total, len(report.Items))
	}

	cliText := FormatCLI(report)
	if !strings.Contains(cliText, "Orbit Doctor") {
		t.Errorf("expected 'Orbit Doctor' header in CLI output")
	}
	if !strings.Contains(cliText, "Sistema Operativo") {
		t.Errorf("expected 'Sistema Operativo' in CLI output")
	}
}

func TestCheckAntigravity(t *testing.T) {
	if item := checkAntigravityAt(t.TempDir(), false); item.Status != StatusOK {
		t.Fatalf("agy is optional: without it the check passes, got %+v", item)
	}
	if item := checkAntigravityAt("", false); item.Status != StatusWarning || item.Remediation == "" {
		t.Fatalf("without a home folder agy can't be looked for: want a warning, got %+v", item)
	}

	home := t.TempDir()
	if item := checkAntigravityAt(home, true); item.Status != StatusWarning || item.Remediation == "" {
		t.Fatalf("agy without Orbit's MCP server must say how to fix it, got %+v", item)
	}

	path := agenthook.AgyGlobalMCPPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mcpServers": {`), 0o600); err != nil {
		t.Fatal(err)
	}
	if item := checkAntigravityAt(home, true); item.Status != StatusWarning || !strings.Contains(item.Message, "JSON") {
		t.Fatalf("a broken file must be reported, got %+v", item)
	}
	if item := checkAntigravityAt(home, true); !strings.HasPrefix(item.Remediation, "Corrige") {
		t.Fatalf("setup-mcp leaves a broken file alone: the fix must start with the file, got %+v", item)
	}

	exe := filepath.Join(t.TempDir(), "orbit.exe")
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := agenthook.InstallAgyMCP(path, exe); err != nil {
		t.Fatal(err)
	}
	if item := checkAntigravityAt(home, true); item.Status != StatusOK {
		t.Fatalf("Orbit registered in agy: want ok, got %+v", item)
	}

	// An entry under Orbit's name that can't run Orbit's MCP server is not a registration.
	missing := filepath.Join(t.TempDir(), "orbit.exe")
	helper := filepath.Join(t.TempDir(), "helper.exe")
	if err := os.WriteFile(helper, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "orbit.exe")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{
		"null":               `null`,
		"a string":           `"orbit.exe mcp"`,
		"an empty object":    `{}`,
		"no args":            `{"command": "orbit.exe"}`,
		"another command":    `{"command": "orbit.exe", "args": ["serve"]}`,
		"args not strings":   `{"command": "orbit.exe", "args": [1]}`,
		"a missing exe":      `{"command": ` + quoteJSON(t, missing) + `, "args": ["mcp"]}`,
		"a name not on PATH": `{"command": "orbit-not-on-path", "args": ["mcp"]}`,
		"a missing program":  `{"command": "no-existe", "args": ["mcp"]}`,
		"another program":    `{"command": ` + quoteJSON(t, helper) + `, "args": ["mcp"]}`,
		"a folder":           `{"command": ` + quoteJSON(t, folder) + `, "args": ["mcp"]}`,
	}
	if runtime.GOOS != "windows" {
		// Unix runs only a file that has permission to run.
		noExec := filepath.Join(t.TempDir(), "orbit")
		if err := os.WriteFile(noExec, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		entries["a file not allowed to run"] = `{"command": ` + quoteJSON(t, noExec) + `, "args": ["mcp"]}`
	}
	for name, entry := range entries {
		if err := os.WriteFile(path, []byte(`{"mcpServers": {"orbit": `+entry+`}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if item := checkAntigravityAt(home, true); item.Status != StatusWarning || item.Remediation == "" {
			t.Errorf("%s: want a warning that says how to fix it, got %+v", name, item)
		}
	}

	// A bare name counts when agy would find Orbit on PATH.
	bin := t.TempDir()
	name := "orbit"
	if runtime.GOOS == "windows" {
		name = "orbit.exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if err := os.WriteFile(path, []byte(`{"mcpServers": {"orbit": {"command": "orbit", "args": ["mcp"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if item := checkAntigravityAt(home, true); item.Status != StatusOK {
		t.Fatalf("Orbit found on PATH: want ok, got %+v", item)
	}
}

func quoteJSON(t *testing.T, s string) string {
	t.Helper()
	out, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
