package plugin

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type storedPluginState struct {
	Enabled bool           `json:"enabled"`
	Config  map[string]any `json:"config"`
}

type Manager struct {
	mu       sync.RWMutex
	dataDir  string
	filePath string
	states   map[string]storedPluginState
}

// Built-in registry of available plugins
var defaultRegistry = []PluginInfo{
	{
		ID:              "groq_whisper",
		Name:            "Groq Whisper Video Transcriber",
		Description:     "Extrae audio de videos (.mp4, .mkv, .mov, .webm) con FFmpeg y los transcribe a velocidad ultra-rápida (LPU) vía Groq Whisper. Expone herramientas automáticas a Claude Code y Antigravity.",
		Icon:            "🎙️",
		Category:        "IA & Transcripción",
		Version:         "1.0.0",
		Author:          "Orbit Core",
		Enabled:         false,
		RequiresRestart: true,
		Config: map[string]any{
			"api_key":         "",
			"model":           "whisper-large-v3-turbo",
			"language":        "auto",
			"with_timestamps": true,
		},
		ConfigSchema: []ConfigField{
			{
				Key:         "api_key",
				Label:       "Groq API Key",
				Type:        "password",
				Placeholder: "gsk_...",
				Help:        "Obtén tu API key gratuita en https://console.groq.com/keys",
				Required:    true,
			},
			{
				Key:     "model",
				Label:   "Modelo de Whisper",
				Type:    "select",
				Options: []string{"whisper-large-v3-turbo", "whisper-large-v3"},
				Default: "whisper-large-v3-turbo",
				Help:    "whisper-large-v3-turbo es ~5x más rápido y económico con calidad sobresaliente",
			},
			{
				Key:     "language",
				Label:   "Idioma base",
				Type:    "select",
				Options: []string{"auto", "es", "en", "pt", "fr", "de", "it"},
				Default: "auto",
				Help:    "auto detecta automáticamente el idioma hablado en la grabación",
			},
			{
				Key:     "with_timestamps",
				Label:   "Incluir marcas de tiempo por defecto",
				Type:    "checkbox",
				Default: true,
				Help:    "Añade marcas de tiempo [MM:SS - MM:SS] en los párrafos transcritos",
			},
		},
	},
	{
		ID:              "clickup",
		Name:            "ClickUp: menciones y respuestas",
		Description:     "Revisa ClickUp cada cierto tiempo y lleva a la bandeja 💬 ClickUp del Cockpit las menciones, las respuestas en hilos donde participaste y los comentarios en tus tickets. Avisa en el dashboard y expone get_clickup_mentions y mark_clickup_mention_done a Claude Code.",
		Icon:            "📬",
		Category:        "Productividad",
		Version:         "1.0.0",
		Author:          "Orbit Core",
		Enabled:         false,
		RequiresRestart: false,
		Config: map[string]any{
			"api_key":          "",
			"workspace_id":     "",
			"interval_minutes": 20,
			"daily_note":       false,
		},
		ConfigSchema: []ConfigField{
			{
				Key:         "api_key",
				Label:       "Token personal de ClickUp",
				Type:        "password",
				Placeholder: "pk_...",
				Help:        "En ClickUp: avatar > Settings > Apps > API Token. Se guarda solo en esta PC.",
				Required:    true,
			},
			{
				Key:         "workspace_id",
				Label:       "ID del workspace (opcional)",
				Type:        "text",
				Placeholder: "1234567",
				Help:        "Vacío = el primer workspace del token. Es el número que aparece en app.clickup.com/<ID>/...",
			},
			{
				Key:     "interval_minutes",
				Label:   "Revisar cada (minutos)",
				Type:    "number",
				Default: 20,
				Help:    "Mínimo 5. Cada revisión hace unas decenas de peticiones a ClickUp.",
			},
			{
				Key:     "daily_note",
				Label:   "Agregarlas también a la nota diaria",
				Type:    "checkbox",
				Default: false,
				Help:    "Además de la bandeja, escribe cada mención nueva como pendiente en la nota del día.",
			},
		},
	},
	{
		ID:   "github_prs",
		Name: "PRs de GitHub",
		Description: "Busca con GitHub CLI (gh) las PRs de la rama de cada bubble cuyo repo esté en github.com y las muestra en su tarjeta (🔀 #78). " +
			"Puede mover el estado de la bubble: 🔀 PR abierta al abrir una PR, y de ahí a ✅ Finalizada cuando sus PRs se mergean. " +
			"Usa la sesión de «gh auth login»: no guarda ningún token. Expone get_bubble_prs a Claude Code.",
		Icon:            "🔀",
		Category:        "Productividad",
		Version:         "1.0.0",
		Author:          "Orbit Core",
		Enabled:         false,
		RequiresRestart: false,
		Config: map[string]any{
			"interval_minutes": 10,
			"auto_status":      true,
		},
		ConfigSchema: []ConfigField{
			{
				Key:     "interval_minutes",
				Label:   "Revisar cada (minutos)",
				Type:    "number",
				Default: 10,
				Help:    "Mínimo 5. Cada revisión hace una consulta a GitHub por repositorio. Requiere gh instalado y con sesión (gh auth login).",
			},
			{
				Key:     "auto_status",
				Label:   "Mover el estado de la bubble según sus PRs",
				Type:    "checkbox",
				Default: true,
				Help:    "🔀 PR abierta cuando tiene una PR abierta, y de 🔀 PR abierta a ✅ Finalizada cuando no le queda ninguna abierta y al menos una está mergeada (las cerradas sin mergear se ignoran). Una bubble en curso, pendiente, en cola o por entregar nunca se finaliza sola. Nunca retrocede, no toca una bubble finalizada y, si cambias el estado a mano, lo respeta hasta que cambien sus PRs.",
			},
		},
	},
}

// Global default manager instance for MCP server access
var (
	globalManager *Manager
	globalMu      sync.RWMutex
)

func SetGlobalManager(m *Manager) {
	globalMu.Lock()
	defer globalMu.Unlock()
	globalManager = m
}

func GetGlobalManager() *Manager {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return globalManager
}

func NewManager(dataDir string) *Manager {
	m := &Manager{
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "plugins.json"),
		states:   make(map[string]storedPluginState),
	}
	m.load()
	SetGlobalManager(m)
	return m
}

func (m *Manager) load() {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := os.ReadFile(m.filePath)
	if err == nil {
		fresh := make(map[string]storedPluginState)
		if err := json.Unmarshal(data, &fresh); err != nil {
			log.Printf("[plugins] advertencia: error al parsear %s: %v", m.filePath, err)
		} else {
			m.states = fresh
		}
	}

	if m.states == nil {
		m.states = make(map[string]storedPluginState)
	}

	for id, st := range m.states {
		if st.Config == nil {
			st.Config = make(map[string]any)
			m.states[id] = st
		}
	}
}

// Reload re-reads stored plugin states from disk
func (m *Manager) Reload() {
	m.load()
}

func (m *Manager) saveLocked() error {
	if err := os.MkdirAll(m.dataDir, 0700); err != nil {
		return fmt.Errorf("error al crear directorio de datos de plugins: %w", err)
	}
	data, err := json.MarshalIndent(m.states, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.filePath, data, 0600)
}

// ListPlugins returns all plugins, optionally masking sensitive fields like api_key
func (m *Manager) ListPlugins(maskSecrets bool) []PluginInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]PluginInfo, 0, len(defaultRegistry))
	for _, def := range defaultRegistry {
		p := def
		// Deep copy config map
		p.Config = make(map[string]any)
		for k, v := range def.Config {
			p.Config[k] = v
		}

		if st, ok := m.states[p.ID]; ok {
			p.Enabled = st.Enabled
			for k, v := range st.Config {
				p.Config[k] = v
			}
		}

		if p.ID == "groq_whisper" {
			if apiKey, _ := p.Config["api_key"].(string); strings.TrimSpace(apiKey) == "" {
				if envKey := os.Getenv("GROQ_API_KEY"); envKey != "" {
					p.Config["api_key"] = envKey
				}
			}
		}

		if maskSecrets {
			if key, ok := p.Config["api_key"].(string); ok && key != "" {
				if len(key) > 8 {
					p.Config["api_key"] = key[:4] + "••••••••" + key[len(key)-4:]
					p.Config["has_api_key"] = true
				} else {
					p.Config["api_key"] = "••••••••"
					p.Config["has_api_key"] = true
				}
			} else {
				p.Config["has_api_key"] = false
			}
		}

		result = append(result, p)
	}
	return result
}

// GetPlugin retrieves a single plugin info
func (m *Manager) GetPlugin(id string, maskSecrets bool) (*PluginInfo, error) {
	list := m.ListPlugins(maskSecrets)
	for _, p := range list {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, fmt.Errorf("plugin no encontrado: %s", id)
}

// IsEnabled checks if a specific plugin is enabled
func (m *Manager) IsEnabled(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if st, ok := m.states[id]; ok {
		return st.Enabled
	}
	return false
}

// GetConfig returns the raw config map of a plugin (unmasked)
func (m *Manager) GetConfig(id string) map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := make(map[string]any)
	for _, def := range defaultRegistry {
		if def.ID == id {
			for k, v := range def.Config {
				cfg[k] = v
			}
			break
		}
	}

	if st, ok := m.states[id]; ok {
		for k, v := range st.Config {
			cfg[k] = v
		}
	}

	// Fallback to env variable if api_key is empty
	if id == "groq_whisper" {
		if apiKey, _ := cfg["api_key"].(string); strings.TrimSpace(apiKey) == "" {
			if envKey := os.Getenv("GROQ_API_KEY"); envKey != "" {
				cfg["api_key"] = envKey
			}
		}
	}

	return cfg
}

// Toggle changes the enabled status of a plugin
func (m *Manager) Toggle(id string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, ok := m.states[id]
	if !ok {
		// Initialize from defaults
		st = storedPluginState{
			Enabled: enabled,
			Config:  make(map[string]any),
		}
		for _, def := range defaultRegistry {
			if def.ID == id {
				for k, v := range def.Config {
					st.Config[k] = v
				}
				break
			}
		}
	} else {
		st.Enabled = enabled
	}

	m.states[id] = st
	return m.saveLocked()
}

// UpdateConfig updates configuration settings for a plugin
func (m *Manager) UpdateConfig(id string, newConfig map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, ok := m.states[id]
	if !ok {
		st = storedPluginState{
			Enabled: false,
			Config:  make(map[string]any),
		}
		for _, def := range defaultRegistry {
			if def.ID == id {
				for k, v := range def.Config {
					st.Config[k] = v
				}
				break
			}
		}
	}

	for k, v := range newConfig {
		// If api_key was masked in UI (contains bullet points) and not changed, don't overwrite
		if k == "api_key" {
			if strVal, ok := v.(string); ok {
				if strings.Contains(strVal, "••") {
					continue
				}
			}
		}
		st.Config[k] = v
	}

	m.states[id] = st
	return m.saveLocked()
}
