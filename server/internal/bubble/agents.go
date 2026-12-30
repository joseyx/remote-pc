package bubble

import (
	"fmt"
	"path"
	"strings"
)

const (
	AgentClaude = "claude"
	AgentAgy    = "agy"
	AgentAuto   = "agent" // resolves to the workspace's default allowed AI agent
)

// AllAgents lists the AI CLI agents supported by Orbit in canonical order.
var AllAgents = []string{AgentClaude, AgentAgy}

// AgyCommand is how Orbit starts Antigravity CLI: in auto mode, which runs the tool calls agy
// judges safe and asks only about the rest, so an agent Orbit opens stops for the user as rarely
// as agy allows. --mode applies to that session only; agy's saved settings stay as they are.
const AgyCommand = "agy --mode auto"

// NormalizeSessionRole is the canonical form of a terminal role as a client sends it: lower case,
// without surrounding spaces, and "shell" when empty. Orbit compares roles exactly ("agy",
// "claude", "server"), among other places when it restores terminals after a restart.
func NormalizeSessionRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "" {
		return "shell"
	}
	return r
}

// LaunchCommand is the command line that starts a terminal of the given role: a bare "agy" for an
// agy terminal becomes AgyCommand. Any other command, an agy one with its own flags included, is
// kept as given.
func LaunchCommand(role, command string) string {
	if strings.EqualFold(strings.TrimSpace(role), AgentAgy) && strings.EqualFold(strings.TrimSpace(command), AgentAgy) {
		return AgyCommand
	}
	return command
}

// IsKnownAgent reports whether id is a supported AI agent identifier ("claude" or "agy").
func IsKnownAgent(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case AgentClaude, AgentAgy:
		return true
	default:
		return false
	}
}

// AgentDisplayName returns a human-readable label for a known AI agent ID.
func AgentDisplayName(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case AgentClaude:
		return "Claude Code"
	case AgentAgy:
		return "Antigravity CLI"
	default:
		return id
	}
}

// NormalizeAllowedAgents validates and normalizes a workspace's allowedAgents list.
// A nil input returns nil (unset: defaults to all supported agents).
// A non-nil empty slice returns a non-nil empty slice (explicitly disables all AI agents).
func NormalizeAllowedAgents(agents []string) ([]string, error) {
	if agents == nil {
		return nil, nil
	}
	seen := make(map[string]bool, len(agents))
	for _, raw := range agents {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if !IsKnownAgent(id) {
			return nil, fmt.Errorf("agente IA no soportado: %q (válidos: claude, agy)", raw)
		}
		seen[id] = true
	}
	out := make([]string, 0, len(seen))
	for _, canonical := range AllAgents {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	return out, nil
}

// EffectiveAllowedAgents returns the active list of allowed AI agents for ws.
// When AllowedAgents is nil (omitted in legacy workspaces.json), all supported agents are allowed.
// When AllowedAgents is an explicit empty slice, no AI agents are allowed (shell-only workspace).
func (ws WorkspaceInfo) EffectiveAllowedAgents() []string {
	if ws.AllowedAgents == nil {
		out := make([]string, len(AllAgents))
		copy(out, AllAgents)
		return out
	}
	norm, err := NormalizeAllowedAgents(ws.AllowedAgents)
	if err != nil {
		seen := make(map[string]bool, len(ws.AllowedAgents))
		for _, raw := range ws.AllowedAgents {
			id := strings.ToLower(strings.TrimSpace(raw))
			if IsKnownAgent(id) {
				seen[id] = true
			}
		}
		out := make([]string, 0, len(seen))
		for _, canonical := range AllAgents {
			if seen[canonical] {
				out = append(out, canonical)
			}
		}
		return out
	}
	return norm
}

// IsAgentAllowed reports whether the given role/agent is permitted in ws.
// Non-AI roles (e.g. "shell", "server", "") are always allowed.
func (ws WorkspaceInfo) IsAgentAllowed(agent string) bool {
	id := strings.ToLower(strings.TrimSpace(agent))
	if !IsKnownAgent(id) {
		return true
	}
	for _, allowed := range ws.EffectiveAllowedAgents() {
		if allowed == id {
			return true
		}
	}
	return false
}

// DefaultAgent returns the primary allowed AI agent for ws, or "" if no AI agents are enabled.
func (ws WorkspaceInfo) DefaultAgent() string {
	allowed := ws.EffectiveAllowedAgents()
	if len(allowed) == 0 {
		return ""
	}
	return allowed[0]
}

// ResolveSessionRole normalizes a requested bubble session role ("shell", "claude", "agy", "agent", or "")
// against ws's AllowedAgents. Returns the resolved role or an error if the agent is disallowed.
func (ws WorkspaceInfo) ResolveSessionRole(requested string) (string, error) {
	role := strings.ToLower(strings.TrimSpace(requested))
	if role == "" {
		return "shell", nil
	}
	if role == AgentAuto {
		def := ws.DefaultAgent()
		if def == "" {
			wsLabel := ws.Name
			if wsLabel == "" {
				wsLabel = ws.ID
			}
			return "", fmt.Errorf("el workspace %s no tiene agentes IA habilitados (solo permite terminal shell)", wsLabel)
		}
		return def, nil
	}
	if IsKnownAgent(role) && !ws.IsAgentAllowed(role) {
		return "", ws.AgentNotAllowedError(role)
	}
	return role, nil
}

// DetectAgentFromCommand infers whether an executable command line launches a known AI agent.
// Normalizes Windows backslashes so Windows paths are also recognized on Linux/macOS.
func DetectAgentFromCommand(command string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return ""
	}
	token := cmd
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			token = cmd[1 : 1+end]
		}
	} else if idx := strings.IndexAny(cmd, " \t"); idx >= 0 {
		token = cmd[:idx]
	}
	normalized := strings.ReplaceAll(token, "\\", "/")
	base := strings.ToLower(path.Base(normalized))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	if IsKnownAgent(base) {
		return base
	}
	return ""
}

// DetectAgentFromSession infers whether a session creation request targets a known AI agent
// based on its role or executable command name. Returns "" for regular shells/servers.
func DetectAgentFromSession(role, command string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	if IsKnownAgent(r) {
		return r
	}
	return DetectAgentFromCommand(command)
}

// AgentNotAllowedError builds a clear Spanish error explaining which agents are permitted in ws.
func (ws WorkspaceInfo) AgentNotAllowedError(agent string) error {
	allowed := ws.EffectiveAllowedAgents()
	wsLabel := ws.Name
	if wsLabel == "" {
		wsLabel = ws.ID
	}
	if len(allowed) == 0 {
		return fmt.Errorf("el agente %s no está habilitado para el workspace %s (este workspace solo permite terminal shell)", AgentDisplayName(agent), wsLabel)
	}
	names := make([]string, 0, len(allowed))
	for _, a := range allowed {
		names = append(names, AgentDisplayName(a))
	}
	return fmt.Errorf("el agente %s no está habilitado para el workspace %s (permitidos: %s)", AgentDisplayName(agent), wsLabel, strings.Join(names, ", "))
}

func cloneWorkspaceInfo(ws WorkspaceInfo) WorkspaceInfo {
	if ws.AllowedAgents != nil {
		cp := make([]string, len(ws.AllowedAgents))
		copy(cp, ws.AllowedAgents)
		ws.AllowedAgents = cp
	}
	return ws
}
