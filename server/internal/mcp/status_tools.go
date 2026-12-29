package mcp

import (
	"fmt"
	"os"
	"strings"

	"orbit/internal/pty"
)

// StatusTools let the agent tell Orbit how its work goes (Orbit 2.0, signal 1 of the agent state
// model: docs/orbit-2.0/README.md#agent-state-model). They are base tools, appended to Tools at init.
var StatusTools = []Tool{
	{
		Name: "report_status",
		Description: "Informa a Orbit en qué va tu trabajo, para que el usuario lo vea en la tarjeta de la bubble sin " +
			"abrir tu terminal. Llámala al empezar una tarea (working, con lo que vas a hacer), cuando necesites una " +
			"decisión o ayuda del usuario para seguir (blocked, con lo que necesitas) y al terminar (done, con lo que " +
			"quedó hecho). Con done, la tarjeta pasa a «Terminó» cuando termina tu turno; con blocked, a «Te necesita». " +
			"El reporte vale para el turno actual: en el siguiente, vuelve a reportar.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"state": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"working", "blocked", "done"},
					"description": "working: empezaste o avanzas. blocked: necesitas al usuario para seguir. done: terminaste la tarea.",
				},
				"summary": map[string]interface{}{
					"type": "string",
					"description": "Una línea, en el idioma del usuario, sobre lo que haces, lo que necesitas o lo que quedó hecho " +
						"(p. ej. «agregando reintentos al scraper, 3 de 5 criterios listos»). Se corta a 280 caracteres.",
				},
			},
			"required": []string{"state", "summary"},
		},
	},
}

func init() {
	Tools = append(Tools, StatusTools...)
}

// reportInstructions asks the agent to keep report_status up to date. They go out only inside an
// Orbit terminal: elsewhere Orbit has no card to show and refuses the report.
const reportInstructions = "Corres en una terminal de Orbit, que le muestra al usuario en qué va cada agente sin abrir su terminal. " +
	"En cada tarea de varios pasos, mantén tu estado al día con report_status, aunque el usuario no lo pida: " +
	"working al empezar, con lo que vas a hacer; blocked cuando necesites una decisión o ayuda del usuario para seguir, con lo que necesitas; " +
	"y done al terminar, con lo que quedó hecho. Una respuesta corta no necesita reporte. " +
	"Si report_status responde que Orbit no encontró tu terminal, no la vuelvas a llamar en esta sesión."

// serverInstructions are the instructions Orbit's MCP server gives its client: the report_status
// request when the server runs in an Orbit terminal (ORBIT_SESSION_ID set), none otherwise.
func serverInstructions() string {
	if strings.TrimSpace(os.Getenv(pty.SessionIDEnv)) == "" {
		return ""
	}
	return reportInstructions
}

var reportStateLabels = map[string]string{
	"working": "trabajando",
	"blocked": "te necesita",
	"done":    "terminó",
}

// handleReportStatus sends the agent's report to the daemon, naming the terminal it runs in when the
// CLI passed ORBIT_SESSION_ID on to this MCP server, and its folder for the bubble fallback. It never
// starts Orbit: a report only means something for a terminal of a running Orbit.
func handleReportStatus(args map[string]interface{}) (string, error) {
	state, _ := args["state"].(string)
	state = strings.ToLower(strings.TrimSpace(state))
	if _, ok := reportStateLabels[state]; !ok {
		return "", fmt.Errorf("state inválido %q: usa working, blocked o done", state)
	}
	summary, _ := args["summary"].(string)
	if strings.TrimSpace(summary) == "" {
		return "", fmt.Errorf("falta summary: una línea sobre lo que haces, necesitas o terminaste")
	}
	sessionID := strings.TrimSpace(os.Getenv(pty.SessionIDEnv))
	cwd, err := os.Getwd()
	if err != nil {
		if sessionID == "" {
			return "", fmt.Errorf("no se pudo leer la carpeta de trabajo para encontrar tu terminal en Orbit: %w", err)
		}
		cwd = "" // the terminal's ID is enough
	}
	body := map[string]string{
		"sessionId": sessionID,
		"cwd":       cwd,
		"state":     state,
		"summary":   summary,
	}
	var resp struct {
		SessionID string `json:"sessionId"`
		Name      string `json:"name"`
		BubbleID  string `json:"bubbleId"`
		Summary   string `json:"summary"`
	}
	if err := apiRequest("/api/agents/reports", "POST", body, &resp, true); err != nil {
		return "", err
	}
	where := resp.Name
	if where == "" {
		where = resp.SessionID
	}
	if resp.BubbleID != "" {
		where += " (bubble " + resp.BubbleID + ")"
	}
	return fmt.Sprintf("✅ Orbit muestra tu estado: %s — %s\nTerminal: %s", reportStateLabels[state], resp.Summary, where), nil
}
