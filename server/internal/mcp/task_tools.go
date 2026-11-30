package mcp

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// TaskTools read and edit a bubble's task sheet (its TASK.md, shown in the Cockpit's "Tarea" tab).
// They are base tools, appended to Tools at init like ProjectTools.
var TaskTools = []Tool{
	{
		Name: "get_bubble_task",
		Description: "Muestra la ficha de la tarea de una bubble (su TASK.md, la pestaña «📋 Tarea» del Cockpit): " +
			"descripción, criterios de aceptación con su avance, notas de trabajo y el último handoff de esa bubble. " +
			"Úsala para retomar el hilo de una tarea. Sin bubble_id usa la bubble del directorio actual.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"bubble_id": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. ID o nombre de la bubble (p. ej. 'TAR-1150'). Por defecto, la del directorio actual.",
				},
			},
		},
	},
	{
		Name: "update_bubble_task",
		Description: "Actualiza la ficha de la tarea (TASK.md) de una bubble: la descripción (por ejemplo la del ticket del " +
			"tracker externo, que lees con tu propio conector y pasas en Markdown), los criterios de aceptación y las notas " +
			"de trabajo. Solo cambia las secciones que envíes; el resto del archivo queda igual. Los criterios que ya " +
			"estaban marcados siguen marcados si su texto no cambia. Si la bubble no tiene TASK.md, lo crea con sus datos. " +
			"Sin bubble_id usa la bubble del directorio actual.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"bubble_id": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. ID o nombre de la bubble (p. ej. 'TAR-1150'). Por defecto, la del directorio actual.",
				},
				"description": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. Descripción de la tarea en Markdown. Reemplaza la sección de descripción (u «Objetivo»).",
				},
				"criteria": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Opcional. Criterios de aceptación, uno por elemento (sin «- [ ]»). Reemplazan la lista actual.",
				},
				"notes": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. Notas de trabajo en Markdown. Reemplazan las actuales, salvo con append_notes.",
				},
				"append_notes": map[string]interface{}{
					"type":        "boolean",
					"description": "Opcional. true agrega notes al final de las notas existentes en vez de reemplazarlas.",
				},
			},
		},
	},
}

func init() {
	Tools = append(Tools, TaskTools...)
}

type taskDocResponse struct {
	Doc struct {
		BubbleID   string `json:"bubbleId"`
		Path       string `json:"path"`
		Content    string `json:"content"`
		Exists     bool   `json:"exists"`
		Checkboxes int    `json:"checkboxes"`
		Checked    int    `json:"checked"`
	} `json:"doc"`
	LastHandoff *struct {
		Date    string `json:"date"`
		Time    string `json:"time"`
		Status  string `json:"status"`
		Summary string `json:"summary"`
		Pending string `json:"pending"`
	} `json:"lastHandoff"`
}

// resolveTaskBubble finds the bubble by exact id or name, then by a unique partial match, or, with
// an empty ref, the bubble that contains the current directory.
func resolveTaskBubble(ref string) (map[string]interface{}, error) {
	var bubbles []map[string]interface{}
	if err := apiRequest("/api/bubbles", "GET", nil, &bubbles, false); err != nil {
		return nil, fmt.Errorf("error al consultar bubbles: %w", err)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		cwd, _ := os.Getwd()
		if b := bubbleForDir(bubbles, cwd); b != nil {
			return b, nil
		}
		return nil, fmt.Errorf("el directorio actual no pertenece a ninguna bubble: indica bubble_id")
	}
	field := func(b map[string]interface{}, k string) string { s, _ := b[k].(string); return s }
	for _, b := range bubbles {
		if strings.EqualFold(field(b, "id"), ref) || strings.EqualFold(field(b, "name"), ref) {
			return b, nil
		}
	}
	var partial []map[string]interface{}
	low := strings.ToLower(ref)
	for _, b := range bubbles {
		if strings.Contains(strings.ToLower(field(b, "id")), low) || strings.Contains(strings.ToLower(field(b, "name")), low) {
			partial = append(partial, b)
		}
	}
	switch len(partial) {
	case 1:
		return partial[0], nil
	case 0:
		return nil, fmt.Errorf("no hay ninguna bubble %q", ref)
	}
	var ids []string
	for _, b := range partial {
		ids = append(ids, "`"+field(b, "id")+"`")
	}
	return nil, fmt.Errorf("%q coincide con varias bubbles: %s. Usa su ID", ref, strings.Join(ids, ", "))
}

func taskDocPath(bubbleID string) string {
	return "/api/bubbles/" + url.PathEscape(bubbleID) + "/task"
}

func handleGetBubbleTask(args map[string]interface{}) (string, error) {
	ref, _ := args["bubble_id"].(string)
	b, err := resolveTaskBubble(ref)
	if err != nil {
		return err.Error(), nil
	}
	id, _ := b["id"].(string)
	name, _ := b["name"].(string)

	var res taskDocResponse
	if err := apiRequest(taskDocPath(id), "GET", nil, &res, false); err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "📋 **Ficha de %s** (%s)\n", name, mdCode(id))
	if !res.Doc.Exists {
		sb.WriteString("\nEsta bubble todavía no tiene TASK.md. Créalo con update_bubble_task (por ejemplo con la descripción del ticket).\n")
	} else {
		fmt.Fprintf(&sb, "- **Archivo:** %s\n", mdCode(res.Doc.Path))
		if res.Doc.Checkboxes > 0 {
			fmt.Fprintf(&sb, "- **Casillas marcadas:** %d de %d\n", res.Doc.Checked, res.Doc.Checkboxes)
		}
		sb.WriteString("\n---\n\n")
		sb.WriteString(strings.TrimSpace(res.Doc.Content))
		sb.WriteString("\n")
	}
	if h := res.LastHandoff; h != nil {
		fmt.Fprintf(&sb, "\n---\n\n🌙 **Último handoff** (%s %s, %s)\n", h.Date, h.Time, h.Status)
		if s := strings.TrimSpace(h.Summary); s != "" {
			sb.WriteString("\n**Hecho:**\n" + s + "\n")
		}
		if p := strings.TrimSpace(h.Pending); p != "" {
			sb.WriteString("\n**Pendiente:**\n" + p + "\n")
		}
	}
	return sb.String(), nil
}

// taskDocPatch is one PATCH /api/bubbles/{id}/task/sections/{section} call of update_bubble_task.
type taskDocPatch struct {
	section string
	body    map[string]interface{}
	label   string // what the reply says was saved
}

// taskDocPatches turns the update_bubble_task arguments into section patches, in file order.
func taskDocPatches(args map[string]interface{}) []taskDocPatch {
	var patches []taskDocPatch
	if d, ok := args["description"].(string); ok && strings.TrimSpace(d) != "" {
		patches = append(patches, taskDocPatch{"description", map[string]interface{}{"body": d}, "descripción"})
	}
	if raw, ok := args["criteria"].([]interface{}); ok {
		items := make([]string, 0, len(raw))
		for _, it := range raw {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				items = append(items, s)
			}
		}
		patches = append(patches, taskDocPatch{"criteria", map[string]interface{}{"items": items}, strconv.Itoa(len(items)) + " criterio(s)"})
	}
	if n, ok := args["notes"].(string); ok && strings.TrimSpace(n) != "" {
		appendNotes, _ := args["append_notes"].(bool)
		label := "notas"
		if appendNotes {
			label = "nota agregada"
		}
		patches = append(patches, taskDocPatch{"notes", map[string]interface{}{"body": n, "append": appendNotes}, label})
	}
	return patches
}

func handleUpdateBubbleTask(args map[string]interface{}) (string, error) {
	patches := taskDocPatches(args)
	if len(patches) == 0 {
		return "No hay nada que actualizar: envía description, criteria o notes.", nil
	}
	ref, _ := args["bubble_id"].(string)
	b, err := resolveTaskBubble(ref)
	if err != nil {
		return err.Error(), nil
	}
	id, _ := b["id"].(string)
	name, _ := b["name"].(string)

	var res taskDocResponse
	var done []string
	for _, p := range patches {
		if err := apiRequest(taskDocPath(id)+"/sections/"+p.section, "PATCH", p.body, &res, false); err != nil {
			if len(done) > 0 {
				return "", fmt.Errorf("se guardó %s, pero falló %s: %w", strings.Join(done, ", "), p.label, err)
			}
			return "", err
		}
		done = append(done, p.label)
	}
	return fmt.Sprintf("✅ Ficha de **%s** actualizada: %s.\n- **Archivo:** %s\n- La pestaña «📋 Tarea» del Cockpit ya lo muestra.",
		name, strings.Join(done, ", "), mdCode(res.Doc.Path)), nil
}
