package doctor

import (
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

	if _, err := agenthook.InstallAgyMCP(path+".new", `C:\Orbit\orbit.exe`); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	if item := checkAntigravityAt(home, true); item.Status != StatusOK {
		t.Fatalf("Orbit registered in agy: want ok, got %+v", item)
	}
}
