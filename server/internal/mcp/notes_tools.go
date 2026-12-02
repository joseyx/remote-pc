package mcp

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// NoteTools read and write the personal notes shown in the Cockpit's "💡 Notas" tab: tips,
// commands and lessons worth keeping across projects. They are base tools, appended to Tools at
// init like TaskTools.
var NoteTools = []Tool{
	{
		Name: "list_notes",
		Description: "Lista las notas personales de Orbit (pestaña «💡 Notas» del Cockpit): tips, comandos y lecciones " +
			"que conviene recordar entre proyectos. Devuelve título, ID, etiquetas, fecha y un extracto, de la más reciente " +
			"a la más antigua, más las etiquetas existentes. Consúltala antes de guardar un tip para no duplicarlo.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. Palabras a buscar en título, etiquetas y contenido (todas deben aparecer; ignora mayúsculas y tildes).",
				},
				"tag": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. Solo las notas con esta etiqueta (p. ej. 'antigravity').",
				},
			},
		},
	},
	{
		Name:        "get_note",
		Description: "Muestra una nota personal completa (Markdown) por su ID o por su título exacto.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"note_id": map[string]interface{}{
					"type":        "string",
					"description": "ID de la nota (lo da list_notes), p. ej. 'antigravity-ahorro-de-cuota'.",
				},
				"title": map[string]interface{}{
					"type":        "string",
					"description": "Alternativa a note_id: título exacto de la nota (ignora mayúsculas y tildes).",
				},
			},
		},
	},
	{
		Name: "save_note",
		Description: "Crea una nota personal en Orbit (pestaña «💡 Notas»), o reemplaza una existente si indicas note_id. " +
			"Úsala para tips, comandos o lecciones que el usuario quiere conservar (no para la ficha de una tarea: " +
			"update_bubble_task; ni para el diario del día: append_daily_note). Sin note_id, si ya existe una nota con el " +
			"mismo título no crea otra: te lo indica para que uses append_note o pases note_id. Con note_id reemplaza " +
			"título, contenido y etiquetas: léela antes con get_note para no perder lo que tenía.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"title": map[string]interface{}{
					"type":        "string",
					"description": "Título de la nota (corto y buscable, p. ej. 'Antigravity: ahorro de cuota').",
				},
				"body": map[string]interface{}{
					"type":        "string",
					"description": "Contenido en Markdown: viñetas, comandos en bloques de código, enlaces.",
				},
				"tags": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Opcional. Etiquetas (p. ej. ['antigravity', 'cuota']). Minúsculas, sin espacios.",
				},
				"note_id": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. ID de una nota existente para reemplazarla.",
				},
			},
			"required": []string{"title", "body"},
		},
	},
	{
		Name: "append_note",
		Description: "Agrega texto al final de una nota personal sin tocar lo que ya tiene (ideal para sumar un tip nuevo " +
			"a una nota temática). Busca la nota por note_id o por título exacto; si no existe una con ese título, la crea. " +
			"Las etiquetas que pases se suman a las que ya tenía.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"text": map[string]interface{}{
					"type":        "string",
					"description": "Texto en Markdown a agregar (p. ej. '- Responder antes de 5 min mantiene la caché del modelo').",
				},
				"title": map[string]interface{}{
					"type":        "string",
					"description": "Título de la nota. Si no existe ninguna con ese título, se crea.",
				},
				"note_id": map[string]interface{}{
					"type":        "string",
					"description": "Alternativa a title: ID de una nota existente.",
				},
				"tags": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Opcional. Etiquetas a sumar a la nota.",
				},
			},
			"required": []string{"text"},
		},
	},
}

func init() {
	Tools = append(Tools, NoteTools...)
}

type noteDTO struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Tags    []string `json:"tags"`
	Body    string   `json:"body"`
	Excerpt string   `json:"excerpt"`
	Updated string   `json:"updated"`
	Path    string   `json:"path"`
}

type noteResponse struct {
	Note noteDTO `json:"note"`
}

type noteListResponse struct {
	Notes []noteDTO `json:"notes"`
	Tags  []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"tags"`
	Dir string `json:"dir"`
}

func notePath(id string) string { return "/api/notes/" + url.PathEscape(id) }

func argText(args map[string]interface{}, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

// noteTagsArg accepts a list of tags or a single comma-separated string.
func noteTagsArg(args map[string]interface{}) []string {
	var out []string
	switch v := args["tags"].(type) {
	case []interface{}:
		for _, it := range v {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func formatNoteTime(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("2006-01-02 15:04")
}

func formatNoteTags(tags []string) string {
	if len(tags) == 0 {
		return "sin etiquetas"
	}
	parts := make([]string, len(tags))
	for i, t := range tags {
		parts[i] = "#" + t
	}
	return strings.Join(parts, " ")
}

// findNoteByTitle returns the note with that exact title (ignoring case and accents), if any.
func findNoteByTitle(title string) (*noteDTO, error) {
	var res noteListResponse
	if err := apiRequest("/api/notes?title="+url.QueryEscape(title), "GET", nil, &res, false); err != nil {
		return nil, err
	}
	if len(res.Notes) == 0 {
		return nil, nil
	}
	return &res.Notes[0], nil
}

func handleListNotes(args map[string]interface{}) (string, error) {
	q := url.Values{}
	if s := argText(args, "query"); s != "" {
		q.Set("q", s)
	}
	if s := argText(args, "tag"); s != "" {
		q.Set("tag", s)
	}
	path := "/api/notes"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var res noteListResponse
	if err := apiRequest(path, "GET", nil, &res, false); err != nil {
		return "", err
	}

	var sb strings.Builder
	filtered := len(q) > 0
	switch {
	case len(res.Notes) == 0 && filtered:
		sb.WriteString("💡 Ninguna nota coincide con la búsqueda.\n")
	case len(res.Notes) == 0:
		sb.WriteString("💡 Todavía no hay notas. Crea la primera con save_note.\n")
	default:
		fmt.Fprintf(&sb, "💡 **Notas** (%d)\n\n", len(res.Notes))
		for _, n := range res.Notes {
			fmt.Fprintf(&sb, "- **%s** (%s) · %s · %s\n", n.Title, mdCode(n.ID), formatNoteTags(n.Tags), formatNoteTime(n.Updated))
			if e := strings.TrimSpace(n.Excerpt); e != "" {
				fmt.Fprintf(&sb, "  %s\n", e)
			}
		}
	}
	if len(res.Tags) > 0 {
		parts := make([]string, len(res.Tags))
		for i, t := range res.Tags {
			parts[i] = fmt.Sprintf("%s (%d)", t.Name, t.Count)
		}
		fmt.Fprintf(&sb, "\n**Etiquetas:** %s\n", strings.Join(parts, ", "))
	}
	if res.Dir != "" {
		fmt.Fprintf(&sb, "**Carpeta:** %s\n", mdCode(res.Dir))
	}
	return sb.String(), nil
}

func handleGetNote(args map[string]interface{}) (string, error) {
	id, title := argText(args, "note_id"), argText(args, "title")
	if id == "" && title == "" {
		return "", fmt.Errorf("indica note_id o title")
	}
	var n noteDTO
	if id != "" {
		var res noteResponse
		if err := apiRequest(notePath(id), "GET", nil, &res, false); err != nil {
			return "", err
		}
		n = res.Note
	} else {
		found, err := findNoteByTitle(title)
		if err != nil {
			return "", err
		}
		if found == nil {
			return fmt.Sprintf("No hay ninguna nota titulada %q. Busca con list_notes.", title), nil
		}
		n = *found
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "💡 **%s** (%s)\n", n.Title, mdCode(n.ID))
	fmt.Fprintf(&sb, "- **Etiquetas:** %s\n", formatNoteTags(n.Tags))
	fmt.Fprintf(&sb, "- **Actualizada:** %s\n", formatNoteTime(n.Updated))
	if n.Path != "" {
		fmt.Fprintf(&sb, "- **Archivo:** %s\n", mdCode(n.Path))
	}
	sb.WriteString("\n---\n\n")
	sb.WriteString(strings.TrimSpace(n.Body))
	sb.WriteString("\n")
	return sb.String(), nil
}

func handleSaveNote(args map[string]interface{}) (string, error) {
	title := argText(args, "title")
	body, _ := args["body"].(string)
	if title == "" {
		return "", fmt.Errorf("falta title")
	}
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("falta body")
	}
	tags := noteTagsArg(args)
	if tags == nil {
		tags = []string{}
	}

	if id := argText(args, "note_id"); id != "" {
		var res noteResponse
		payload := map[string]interface{}{"title": title, "body": body, "tags": tags}
		if err := apiRequest(notePath(id), "PUT", payload, &res, false); err != nil {
			return "", err
		}
		return fmt.Sprintf("✅ Nota **%s** (%s) reemplazada. Se ve en la pestaña «💡 Notas» del Cockpit.", res.Note.Title, mdCode(res.Note.ID)), nil
	}

	existing, err := findNoteByTitle(title)
	if err != nil {
		return "", err
	}
	if existing != nil {
		return fmt.Sprintf("⚠️ Ya existe una nota titulada **%s** (%s); no se creó otra. Para sumarle contenido usa append_note "+
			"con note_id=%q; para reemplazarla, save_note con ese note_id (léela antes con get_note).",
			existing.Title, mdCode(existing.ID), existing.ID), nil
	}
	var res noteResponse
	if err := apiRequest("/api/notes", "POST", map[string]interface{}{"title": title, "body": body, "tags": tags}, &res, false); err != nil {
		return "", err
	}
	return fmt.Sprintf("✅ Nota **%s** creada (%s, %s). Se ve en la pestaña «💡 Notas» del Cockpit.",
		res.Note.Title, mdCode(res.Note.ID), formatNoteTags(res.Note.Tags)), nil
}

func handleAppendNote(args map[string]interface{}) (string, error) {
	text, _ := args["text"].(string)
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("falta text")
	}
	id, title := argText(args, "note_id"), argText(args, "title")
	if id == "" && title == "" {
		return "", fmt.Errorf("indica title (se crea la nota si no existe) o note_id")
	}
	tags := noteTagsArg(args)
	if tags == nil {
		tags = []string{}
	}

	if id == "" {
		existing, err := findNoteByTitle(title)
		if err != nil {
			return "", err
		}
		if existing == nil {
			var res noteResponse
			if err := apiRequest("/api/notes", "POST", map[string]interface{}{"title": title, "body": text, "tags": tags}, &res, false); err != nil {
				return "", err
			}
			return fmt.Sprintf("✅ No existía una nota **%s**: se creó (%s) con el texto.", res.Note.Title, mdCode(res.Note.ID)), nil
		}
		id = existing.ID
	}
	var res noteResponse
	if err := apiRequest(notePath(id)+"/append", "POST", map[string]interface{}{"text": text, "tags": tags}, &res, false); err != nil {
		return "", err
	}
	return fmt.Sprintf("✅ Agregado a la nota **%s** (%s).", res.Note.Title, mdCode(res.Note.ID)), nil
}
