package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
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
	for name, entry := range map[string]string{
		"null":             `null`,
		"a string":         `"orbit.exe mcp"`,
		"an empty object":  `{}`,
		"no args":          `{"command": "orbit.exe"}`,
		"another command":  `{"command": "orbit.exe", "args": ["serve"]}`,
		"args not strings": `{"command": "orbit.exe", "args": [1]}`,
		"a missing exe":    `{"command": ` + quoteJSON(t, missing) + `, "args": ["mcp"]}`,
	} {
		if err := os.WriteFile(path, []byte(`{"mcpServers": {"orbit": `+entry+`}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if item := checkAntigravityAt(home, true); item.Status != StatusWarning || item.Remediation == "" {
			t.Errorf("%s: want a warning that says how to fix it, got %+v", name, item)
		}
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
