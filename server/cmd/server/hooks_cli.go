package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

// setupHooksCLI handles `orbit setup-hooks [--data-dir DIR]`: it installs Orbit's hook in
// Antigravity CLI's global hooks file, pointing at this binary. --data-dir is passed on to the hook
// so that a development build reports to its own daemon.
func setupHooksCLI(exePath string, args []string) int {
	fs := flag.NewFlagSet("setup-hooks", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data folder of the daemon the hook reports to")
	if err := fs.Parse(args); err != nil {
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
	path := agenthook.AgyGlobalHooksPath(home)
	command := agenthook.AgyHookCommand(exePath, extra...)
	changed, err := agenthook.InstallAgy(path, command)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se pudo instalar el hook de Antigravity: %v\n", err)
		return 1
	}
	if changed {
		fmt.Printf("✅ Hook de Orbit instalado en %s\n   Comando: %s\n", path, command)
	} else {
		fmt.Printf("✅ El hook de Orbit ya estaba instalado en %s\n", path)
	}
	return 0
}

// uninstallHooksCLI handles `orbit uninstall-hooks`.
func uninstallHooksCLI() int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se encontró la carpeta del usuario: %v\n", err)
		return 1
	}
	path := agenthook.AgyGlobalHooksPath(home)
	changed, err := agenthook.UninstallAgy(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se pudo quitar el hook de Antigravity: %v\n", err)
		return 1
	}
	if changed {
		fmt.Printf("✅ Hook de Orbit quitado de %s\n", path)
	} else {
		fmt.Println("El hook de Orbit no estaba instalado.")
	}
	return 0
}
