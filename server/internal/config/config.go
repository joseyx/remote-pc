package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Config struct {
	Port         string `json:"port"`
	AuthToken    string `json:"authToken"`
	Host         string `json:"host"`
	DefaultShell string `json:"defaultShell"`
	MaxHistoryKB int    `json:"maxHistoryKB"`
	PIN          string `json:"pin,omitempty"`
	DataDir      string `json:"-"`
}

// GetDataDir determines the central storage folder for runtime data (notes, metadata, state)
func GetDataDir() string {
	if envDir := os.Getenv("ORBIT_DATA_DIR"); envDir != "" {
		_ = os.MkdirAll(envDir, 0755)
		return envDir
	}
	if envDir := os.Getenv("REMOTE_PC_DATA_DIR"); envDir != "" {
		_ = os.MkdirAll(envDir, 0755)
		return envDir
	}

	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)
	home, _ := os.UserHomeDir()
	base := filepath.Base(exeDir)

	if dir, ok := firstExistingDataDir(dataDirCandidates(exeDir, home)); ok {
		return dir
	}

	// 3. Fallback: choose the best location to initialize data
	var targetDir string
	if strings.EqualFold(base, "server") || strings.EqualFold(base, "bin") {
		targetDir = filepath.Join(exeDir, "..", "data")
	} else {
		targetDir = filepath.Join(exeDir, "data")
	}
	_ = os.MkdirAll(targetDir, 0755)
	if !hasDataFiles(targetDir) {
		migrateExistingData(targetDir, hasDataFiles)
	}
	return filepath.Clean(targetDir)
}

// FindDataDir finds the data folder of this binary's daemon as GetDataDir does, but only looks: it
// creates no folder and migrates nothing, so short-lived clients such as `orbit hook` can call it
// on every run. Relative paths (in ORBIT_DATA_DIR or the bare "data" candidate) are read against
// the executable's folder, as the daemon reads them after changing into that folder, never against
// the caller's current folder. It reports false when no such folder exists.
func FindDataDir() (string, bool) {
	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(exeDir, p)
	}
	for _, key := range []string{"ORBIT_DATA_DIR", "REMOTE_PC_DATA_DIR"} {
		if envDir := os.Getenv(key); envDir != "" {
			dir := abs(envDir)
			if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
				return dir, true
			}
			return "", false
		}
	}
	home, _ := os.UserHomeDir()
	candidates := dataDirCandidates(exeDir, home)
	for i, c := range candidates {
		candidates[i] = abs(c)
	}
	return firstExistingDataDir(candidates)
}

// dataDirCandidates lists, in search order, the folders that may hold Orbit's data. The bare
// "data" entry is relative to the current folder, which the daemon sets to exeDir before loading.
func dataDirCandidates(exeDir, home string) []string {
	base := filepath.Base(exeDir)
	var candidates []string

	// If binary is in server/ or bin/, check parent data dir FIRST
	if strings.EqualFold(base, "server") || strings.EqualFold(base, "bin") {
		candidates = append(candidates, filepath.Join(exeDir, "..", "data"))
	}

	candidates = append(candidates,
		filepath.Join(exeDir, "data"),
		"data",
		filepath.Join(exeDir, "..", "data"),
	)

	if runtime.GOOS == "darwin" && home != "" {
		candidates = append(candidates,
			filepath.Join(home, "Library", "Application Support", "Orbit", "data"),
			filepath.Join(home, "Library", "Application Support", "RemotePC", "data"),
		)
	} else if runtime.GOOS != "windows" && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "share", "orbit", "data"),
			filepath.Join(home, ".local", "share", "remotepc", "data"),
		)
	} else if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		candidates = append(candidates,
			filepath.Join(localApp, "Orbit", "data"),
			filepath.Join(localApp, "RemotePC", "data"),
		)
	}
	return candidates
}

// hasDataFiles reports whether dir contains real Orbit data.
func hasDataFiles(dir string) bool {
	indicators := []string{"calendar_notes", "server.config.json", "bubbles_metadata.json", "sessions_state.json"}
	for _, ind := range indicators {
		if _, err := os.Stat(filepath.Join(dir, ind)); err == nil {
			return true
		}
	}
	return false
}

// firstExistingDataDir returns the first candidate that holds Orbit data files or, when none does,
// the first that exists.
func firstExistingDataDir(candidates []string) (string, bool) {
	// 1. First pass: Return first candidate that actually contains existing data files
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			if hasDataFiles(c) {
				return filepath.Clean(c), true
			}
		}
	}

	// 2. Second pass: If none has data, return first candidate directory that already exists
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			return filepath.Clean(c), true
		}
	}
	return "", false
}

func migrateExistingData(targetDir string, hasData func(string) bool) {
	var searchDirs []string

	// 1. Check directories in user PATH
	pathEnv := os.Getenv("PATH")
	for _, p := range filepath.SplitList(pathEnv) {
		if p != "" {
			searchDirs = append(searchDirs, filepath.Join(p, "data"))
			searchDirs = append(searchDirs, filepath.Join(p, "..", "data"))
		}
	}

	// 2. Check Claude Desktop config for existing orbit/remotepc binary directory
	if appData := os.Getenv("APPDATA"); appData != "" {
		claudeCfg := filepath.Join(appData, "Claude", "claude_desktop_config.json")
		if data, err := os.ReadFile(claudeCfg); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, "orbit") || strings.Contains(line, "remotepc") {
					cleanLine := strings.ReplaceAll(line, `\\`, `/`)
					for _, part := range strings.Fields(cleanLine) {
						part = strings.Trim(part, `",:[]{} `)
						if strings.HasSuffix(strings.ToLower(part), ".exe") {
							dir := filepath.Dir(part)
							searchDirs = append(searchDirs, filepath.Join(dir, "data"))
							searchDirs = append(searchDirs, filepath.Join(dir, "..", "data"))
						}
					}
				}
			}
		}
	}

	// 3. Check common user locations
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		searchDirs = append(searchDirs,
			filepath.Join(home, "Documents", "Personal Projects", "Remote PC", "data"),
			filepath.Join(home, "Documents", "Remote PC", "data"),
			filepath.Join(home, "Documents", "Orbit", "data"),
		)
	}

	// Find first source that has real data
	var sourceDir string
	for _, s := range searchDirs {
		cleanS := filepath.Clean(s)
		if cleanS != filepath.Clean(targetDir) && hasData(cleanS) {
			sourceDir = cleanS
			break
		}
	}

	if sourceDir == "" {
		return
	}

	// Copy data from sourceDir to targetDir
	_ = copyDir(sourceDir, targetDir)
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if _, err := os.Stat(target); os.IsNotExist(err) {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			_ = os.WriteFile(target, data, info.Mode())
		}
		return nil
	})
}

// ReadClientConfig returns the port and auth token saved in the server.config.json of the daemon
// whose data folder is dataDir, without LoadConfig's side effects: it parses no flags, generates
// no token and writes nothing. Short-lived clients such as `orbit hook` use it to reach the running
// daemon. LoadConfig saves the values the daemon actually uses (a -port or -token flag, else
// ORBIT_PORT or ORBIT_TOKEN, else the file), so the file alone is the truth and the caller's
// environment is not applied again. With no file, or an empty dataDir, it returns the default port
// and no token.
func ReadClientConfig(dataDir string) (port, token string) {
	port = "8080"
	if strings.TrimSpace(dataDir) == "" {
		return port, ""
	}
	if data, err := os.ReadFile(filepath.Join(dataDir, "server.config.json")); err == nil {
		var parsed struct {
			Port      string `json:"port"`
			AuthToken string `json:"authToken"`
		}
		if json.Unmarshal(data, &parsed) == nil {
			if parsed.Port != "" {
				port = parsed.Port
			}
			token = parsed.AuthToken
		}
	}
	return port, token
}

func LoadConfig() *Config {
	dataDir := GetDataDir()

	defaultShell := "powershell.exe"
	if runtime.GOOS == "darwin" {
		defaultShell = "/bin/zsh"
	} else if runtime.GOOS != "windows" {
		if shell := os.Getenv("SHELL"); shell != "" {
			defaultShell = shell
		} else {
			defaultShell = "/bin/bash"
		}
	}

	cfg := &Config{
		Port:         "8080",
		Host:         "0.0.0.0",
		DefaultShell: defaultShell,
		MaxHistoryKB: 2048, // 2 MB ring buffer per session
		DataDir:      dataDir,
	}

	configPath := filepath.Join(dataDir, "server.config.json")
	// If config doesn't exist in dataDir, check root/exeDir as fallback
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		fallbackPaths := []string{
			"server.config.json",
			filepath.Join(filepath.Dir(dataDir), "server.config.json"),
		}
		for _, fp := range fallbackPaths {
			if _, err := os.Stat(fp); err == nil {
				configPath = fp
				break
			}
		}
	}

	// Load existing persistent configuration if available
	if data, err := os.ReadFile(configPath); err == nil {
		_ = json.Unmarshal(data, cfg)
	}

	portFlag := flag.String("port", "", "Server port (default: 8080 or PORT env)")
	tokenFlag := flag.String("token", "", "Authentication token (or AUTH_TOKEN env)")
	hostFlag := flag.String("host", "", "Listen address (default: 0.0.0.0)")

	if !flag.Parsed() {
		flag.Parse()
	}

	if *portFlag != "" {
		cfg.Port = *portFlag
	} else if envPort := os.Getenv("ORBIT_PORT"); envPort != "" {
		cfg.Port = envPort
	} else if envPort := os.Getenv("REMOTE_PC_PORT"); envPort != "" {
		cfg.Port = envPort
	}

	if *hostFlag != "" {
		cfg.Host = *hostFlag
	}

	if *tokenFlag != "" {
		cfg.AuthToken = *tokenFlag
	} else if envToken := os.Getenv("ORBIT_TOKEN"); envToken != "" {
		cfg.AuthToken = envToken
	} else if envToken := os.Getenv("REMOTE_PC_TOKEN"); envToken != "" {
		cfg.AuthToken = envToken
	} else if cfg.AuthToken == "" {
		// Generate random secure token if none specified
		bytes := make([]byte, 16)
		_, _ = rand.Read(bytes)
		cfg.AuthToken = hex.EncodeToString(bytes)
	}

	// Persist configuration to disk in dataDir
	savePath := filepath.Join(dataDir, "server.config.json")
	if data, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(savePath, data, 0644)
	}

	return cfg
}

// Save persists the configuration to server.config.json in dataDir
func (c *Config) Save() error {
	dataDir := c.DataDir
	if dataDir == "" {
		dataDir = GetDataDir()
	}
	savePath := filepath.Join(dataDir, "server.config.json")
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(savePath, data, 0644)
}

// RotateToken generates a new random token or sets a custom token and persists it
func (c *Config) RotateToken(customToken string) string {
	if customToken != "" {
		c.AuthToken = customToken
	} else {
		bytes := make([]byte, 16)
		_, _ = rand.Read(bytes)
		c.AuthToken = hex.EncodeToString(bytes)
	}
	_ = c.Save()
	return c.AuthToken
}

// SetPIN configures or updates the security PIN
func (c *Config) SetPIN(pin string) error {
	c.PIN = pin
	return c.Save()
}

// RemovePIN clears the configured security PIN
func (c *Config) RemovePIN() error {
	c.PIN = ""
	return c.Save()
}

// VerifyPIN checks whether the provided PIN matches
func (c *Config) VerifyPIN(pin string) bool {
	if c.PIN == "" {
		return true // No PIN configured
	}
	return c.PIN == pin
}
