package agenthook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testOrbitExe = `C:\Program Files\Orbit\orbit.exe`

// agyMCPFixture is an agy MCP file with servers of the user's around an older Orbit entry.
const agyMCPFixture = `{
  "mcpServers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "C:\\work"]},
    "orbit": {"command": "C:\\old\\orbit.exe", "args": ["mcp"], "env": {"ORBIT_LOG": "1"}},
    "github": {"serverUrl": "https://example.com/mcp"}
  },
  "theme": "dark"
}
`

func agyServers(t *testing.T, path string) map[string]any {
	t.Helper()
	servers, ok := readJSON(t, path)["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no mcpServers object", path)
	}
	return servers
}

func TestInstallAgyMCP_CreatesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "mcp_config.json")
	changed, err := InstallAgyMCP(path, testOrbitExe)
	if err != nil || !changed {
		t.Fatalf("InstallAgyMCP: changed=%v err=%v", changed, err)
	}
	orbit, ok := agyServers(t, path)[MCPServerName].(map[string]any)
	if !ok || orbit["command"] != testOrbitExe {
		t.Fatalf("unexpected orbit entry %v", orbit)
	}
	if args, _ := orbit["args"].([]any); len(args) != 1 || args[0] != "mcp" {
		t.Fatalf("want args [mcp], got %v", orbit["args"])
	}
	if _, err := os.Stat(path + ".orbit-backup"); !os.IsNotExist(err) {
		t.Fatalf("a new file needs no backup, stat err=%v", err)
	}
}

func TestInstallAgyMCP_KeepsTheUsersServersAndSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp_config.json")
	if err := os.WriteFile(path, []byte(agyMCPFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := InstallAgyMCP(path, testOrbitExe)
	if err != nil || !changed {
		t.Fatalf("InstallAgyMCP: changed=%v err=%v", changed, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !(strings.Index(text, `"filesystem"`) < strings.Index(text, `"orbit"`) && strings.Index(text, `"orbit"`) < strings.Index(text, `"github"`)) {
		t.Fatalf("the servers must keep their order:\n%s", text)
	}
	if readJSON(t, path)["theme"] != "dark" {
		t.Fatal("other settings must be kept")
	}
	servers := agyServers(t, path)
	orbit := servers[MCPServerName].(map[string]any)
	if orbit["command"] != testOrbitExe {
		t.Fatalf("the command must point at the new Orbit, got %v", orbit["command"])
	}
	if env, _ := orbit["env"].(map[string]any); env["ORBIT_LOG"] != "1" {
		t.Fatalf("Orbit's entry must keep its own env, got %v", orbit)
	}
	if fs, _ := servers["filesystem"].(map[string]any); fs["command"] != "npx" {
		t.Fatalf("the user's servers must be kept, got %v", servers)
	}
	backup, err := os.ReadFile(path + ".orbit-backup")
	if err != nil || string(backup) != agyMCPFixture {
		t.Fatalf("want the original file backed up, err=%v", err)
	}

	again, err := InstallAgyMCP(path, testOrbitExe)
	if err != nil || again {
		t.Fatalf("a second install must change nothing: changed=%v err=%v", again, err)
	}
}

func TestInstallAgyMCP_DropsOnlyAnOrbitLegacyEntry(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"mcpServers": {"remote-pc": {"command": "C:\\repo\\remotepc-server.exe", "args": ["mcp"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAgyMCP(legacy, testOrbitExe); err != nil {
		t.Fatal(err)
	}
	if _, kept := agyServers(t, legacy)[legacyMCPServerName]; kept {
		t.Fatal("an older Orbit entry would list every tool twice: it must go")
	}

	// A server of the user's that shares the legacy name is kept on install and on uninstall, even
	// when its program's name starts like Orbit's.
	for _, command := range []string{"rdp-helper", "orbital-mcp"} {
		theirs := filepath.Join(dir, command+".json")
		content := `{"mcpServers": {"remote-pc": {"command": "` + command + `", "args": []}}}`
		if err := os.WriteFile(theirs, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := InstallAgyMCP(theirs, testOrbitExe); err != nil {
			t.Fatal(err)
		}
		if _, kept := agyServers(t, theirs)[legacyMCPServerName]; !kept {
			t.Fatalf("%s: install must keep the user's server named like the legacy entry", command)
		}
		if _, err := UninstallAgyMCP(theirs); err != nil {
			t.Fatal(err)
		}
		if _, kept := agyServers(t, theirs)[legacyMCPServerName]; !kept {
			t.Fatalf("%s: uninstall must keep the user's server named like the legacy entry", command)
		}
	}
}

func TestInstallAgyMCP_LeavesABrokenFileAlone(t *testing.T) {
	for name, content := range map[string]string{
		"invalid JSON":             `{"mcpServers": {`,
		"mcpServers not an object": `{"mcpServers": ["orbit"]}`,
		"orbit not an object":      `{"mcpServers": {"orbit": "orbit.exe mcp"}}`,
	} {
		path := filepath.Join(t.TempDir(), "mcp_config.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if changed, err := InstallAgyMCP(path, testOrbitExe); err == nil || changed {
			t.Errorf("%s: want an error and no change, got changed=%v err=%v", name, changed, err)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Errorf("%s: the file must be left as it was, got %s", name, data)
		}
	}
}

func TestUninstallAgyMCP_RemovesOnlyOrbit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp_config.json")
	if removed, err := UninstallAgyMCP(path); err != nil || removed {
		t.Fatalf("a missing file has nothing to remove: removed=%v err=%v", removed, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("uninstall must not create the file")
	}
	if err := os.WriteFile(path, []byte(agyMCPFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := UninstallAgyMCP(path)
	if err != nil || !removed {
		t.Fatalf("UninstallAgyMCP: removed=%v err=%v", removed, err)
	}
	servers := agyServers(t, path)
	if _, still := servers[MCPServerName]; still || len(servers) != 2 {
		t.Fatalf("want only the user's two servers left, got %v", servers)
	}
	if again, err := UninstallAgyMCP(path); err != nil || again {
		t.Fatalf("a second uninstall must change nothing: removed=%v err=%v", again, err)
	}
}
