package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/config"
	"orbit/internal/pty"
)

// hookCLI handles `orbit hook <agent> [--data-dir DIR]`, which an agent CLI runs on each hook
// event. It always prints the pass-through response and returns normally (exit 0): a broken hook
// must never block or slow down the agent. --data-dir picks the daemon to report to (its port and
// token); by default it is the data folder this binary's daemon uses, found without creating or
// migrating anything (config.FindDataDir), since the hook runs on every tool call.
func hookCLI(args []string) {
	agent := ""
	if len(args) > 0 {
		agent, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", "", "data folder of the daemon to report to")
	_ = fs.Parse(args)

	dir := *dataDir
	if dir == "" {
		dir, _ = config.FindDataDir() // not found: "" gives the default port and no token
	}
	port, token := config.ReadClientConfig(dir)
	sessionID := os.Getenv(pty.SessionIDEnv) // set when the agent runs in an Orbit terminal
	if err := agenthook.Run(agent, sessionID, os.Stdin, os.Stdout, "http://127.0.0.1:"+port, token, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "orbit hook: %v\n", err)
	}
}

// hookTargets reads the agents named by `orbit setup-hooks` and `orbit uninstall-hooks`: agy,
// claude or all, before or after the flags. With none it gives def.
func hookTargets(fs *flag.FlagSet, args []string, def []string) ([]string, error) {
	var names []string
	for len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		names, args = append(names, args[0]), args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	names = append(names, fs.Args()...)
	if len(names) == 0 {
		return def, nil
	}
	var out []string
	for _, n := range names {
		switch strings.ToLower(n) {
		case agenthook.AgentAgy:
			out = append(out, agenthook.AgentAgy)
		case agenthook.AgentClaude:
			out = append(out, agenthook.AgentClaude)
		case "all":
			out = append(out, agenthook.AgentAgy, agenthook.AgentClaude)
		default:
			return nil, fmt.Errorf("agente desconocido: %q (válidos: agy, claude, all)", n)
		}
	}
	return out, nil
}

// hookFile is where an agent CLI keeps the hooks Orbit installs, and its name for messages.
func hookFile(agent, home string) (path, name string) {
	if agent == agenthook.AgentClaude {
		return agenthook.ClaudeSettingsPath(home, os.Getenv("CLAUDE_CONFIG_DIR")), "Claude Code"
	}
	return agenthook.AgyGlobalHooksPath(home), "Antigravity"
}

// setupHooksCLI handles `orbit setup-hooks [agy|claude|all] [--data-dir DIR]`: it installs
// Orbit's hook, pointing at this binary, in Antigravity CLI's global hooks file (the default) or in
// Claude Code's user settings. --data-dir is passed on to the hook so that a development build
// reports to its own daemon.
func setupHooksCLI(exePath string, args []string) int {
	fs := flag.NewFlagSet("setup-hooks", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data folder of the daemon the hook reports to")
	agents, err := hookTargets(fs, args, []string{agenthook.AgentAgy})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se encontró la carpeta del usuario: %v\n", err)
		return 1
	}
	var extra []string
	if *dataDir != "" {
		abs, err := filepath.Abs(*dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ruta inválida para --data-dir: %v\n", err)
			return 1
		}
		extra = append(extra, "--data-dir", abs)
	}
	code := 0
	for _, agent := range agents {
		path, name := hookFile(agent, home)
		var command string
		var changed bool
		if agent == agenthook.AgentClaude {
			command = displayCommand(append([]string{exePath, "hook", agenthook.AgentClaude}, extra...))
			changed, err = agenthook.InstallClaude(path, exePath, extra...)
		} else {
			command = agenthook.AgyHookCommand(exePath, extra...)
			changed, err = agenthook.InstallAgy(path, command)
		}
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "No se pudo instalar el hook de %s: %v\n", name, err)
			code = 1
		case changed:
			fmt.Printf("✅ Hook de Orbit para %s instalado en %s\n   Comando: %s\n", name, path, command)
		default:
			fmt.Printf("✅ El hook de Orbit para %s ya estaba instalado en %s\n", name, path)
		}
	}
	return code
}

// uninstallHooksCLI handles `orbit uninstall-hooks [agy|claude|all]`; by default it removes both.
func uninstallHooksCLI(args []string) int {
	fs := flag.NewFlagSet("uninstall-hooks", flag.ContinueOnError)
	agents, err := hookTargets(fs, args, []string{agenthook.AgentAgy, agenthook.AgentClaude})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se encontró la carpeta del usuario: %v\n", err)
		return 1
	}
	code := 0
	for _, agent := range agents {
		path, name := hookFile(agent, home)
		var changed bool
		if agent == agenthook.AgentClaude {
			changed, err = agenthook.UninstallClaude(path)
		} else {
			changed, err = agenthook.UninstallAgy(path)
		}
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "No se pudo quitar el hook de %s: %v\n", name, err)
			code = 1
		case changed:
			fmt.Printf("✅ Hook de Orbit quitado de %s (%s)\n", name, path)
		default:
			fmt.Printf("El hook de Orbit para %s no estaba instalado.\n", name)
		}
	}
	return code
}

// displayCommand shows a command given as separate arguments (Claude Code runs it with no shell),
// quoting the ones with spaces so the line reads as what runs.
func displayCommand(parts []string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		if p == "" || strings.ContainsAny(p, " \t") {
			p = `"` + p + `"`
		}
		out[i] = p
	}
	return strings.Join(out, " ")
}
