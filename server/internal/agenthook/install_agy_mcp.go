package agenthook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// MCPServerName is the name Orbit's MCP server is registered under.
const MCPServerName = "orbit"

// legacyMCPServerName is the name older Orbit (Remote PC) builds registered their MCP server under.
const legacyMCPServerName = "remote-pc"

// AgyGlobalMCPPath is Antigravity CLI's global MCP servers file. agy (1.6.5) reads only this one: it
// starts every server listed here for each session, as a child that inherits the session's
// environment, and ignores a project's .agents/mcp_config.json.
func AgyGlobalMCPPath(home string) string {
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

// InstallAgyMCP registers Orbit's MCP server, exePath run with `mcp`, in the agy MCP file at path,
// creating the file if needed. The user's other servers are kept, and so are the other settings of
// Orbit's own entry, such as its env: only its command and arguments are set. An older Orbit entry
// under the legacy name is dropped, since its tools would show up twice. Like InstallAgy it backs the
// file up before its first change and reports whether the file changed.
func InstallAgyMCP(path, exePath string) (bool, error) {
	command, err := json.Marshal(exePath)
	if err != nil {
		return false, err
	}
	return editAgyMCPServers(path, func(servers *orderedObject) (bool, error) {
		entry, err := parseOrderedObject(servers.values[MCPServerName])
		if err != nil {
			return false, errors.New(`la entrada "orbit" de "mcpServers" no es un objeto JSON`)
		}
		changed := entry.set("command", command)
		changed = entry.set("args", json.RawMessage(`["mcp"]`)) || changed
		if changed {
			out, err := entry.marshalIndent()
			if err != nil {
				return false, err
			}
			servers.set(MCPServerName, out)
		}
		if isOrbitMCPEntry(servers.values[legacyMCPServerName]) {
			changed = servers.remove(legacyMCPServerName) || changed
		}
		return changed, nil
	})
}

// UninstallAgyMCP removes Orbit's MCP server from the agy MCP file at path and reports whether it
// was there.
func UninstallAgyMCP(path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return editAgyMCPServers(path, func(servers *orderedObject) (bool, error) {
		removed := servers.remove(MCPServerName)
		if isOrbitMCPEntry(servers.values[legacyMCPServerName]) {
			removed = servers.remove(legacyMCPServerName) || removed
		}
		return removed, nil
	})
}

// editAgyMCPServers applies change to the "mcpServers" object of the agy MCP file at path.
func editAgyMCPServers(path string, change func(servers *orderedObject) (bool, error)) (bool, error) {
	return updateHooksFile(path, func(cfg *orderedObject) (bool, error) {
		servers, err := parseOrderedObject(cfg.values["mcpServers"])
		if err != nil {
			return false, errors.New(`"mcpServers" no es un objeto JSON`)
		}
		changed, err := change(servers)
		if err != nil || !changed {
			return false, err
		}
		out, err := servers.marshalIndent()
		if err != nil {
			return false, err
		}
		return cfg.set("mcpServers", out), nil
	})
}

// isOrbitMCPEntry reports whether an MCP server entry runs an Orbit (or Remote PC) program, so a
// server of the user's that happens to share the legacy name is never touched.
func isOrbitMCPEntry(raw json.RawMessage) bool {
	var entry struct {
		Command string `json:"command"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &entry) != nil {
		return false
	}
	return entry.Command != "" && IsOrbitExe(entry.Command)
}
