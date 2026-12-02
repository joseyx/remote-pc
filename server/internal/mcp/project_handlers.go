package mcp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"orbit/internal/bubble"
	"orbit/internal/project"
)

// projectStartTimeout covers workspaces whose bubble creation clones a database.
const projectStartTimeout = 10 * time.Minute

func requiredString(args map[string]interface{}, name string) (string, error) {
	v, _ := args[name].(string)
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("falta '%s'", name)
	}
	return v, nil
}

func projectPath(id string, rest ...string) string {
	p := "/api/projects/" + url.PathEscape(id)
	for _, r := range rest {
		p += "/" + url.PathEscape(r)
	}
	return p
}

func handleListProjects(args map[string]interface{}) (string, error) {
	path := "/api/projects"
	if ws, _ := args["workspace"].(string); strings.TrimSpace(ws) != "" {
		path += "?workspace=" + url.QueryEscape(strings.TrimSpace(ws))
	}
	var res struct {
		Projects   []project.Summary `json:"projects"`
		ReadyCount int               `json:"readyCount"`
	}
	if err := apiRequest(path, "GET", nil, &res, false); err != nil {
		return "", fmt.Errorf("error al consultar los proyectos en Orbit: %w", err)
	}
	return formatProjectList(res.Projects, res.ReadyCount), nil
}

func handleGetProject(args map[string]interface{}) (string, error) {
	id, err := requiredString(args, "project_id")
	if err != nil {
		return "", err
	}
	var v project.View
	if err := apiRequest(projectPath(id), "GET", nil, &v, false); err != nil {
		return "", fmt.Errorf("error al consultar el proyecto %s: %w", id, err)
	}
	return formatProjectView(v), nil
}

// handleSaveProject creates the project, or replaces its definition when the caller named an
// existing one with an explicit "id". An id derived from the name never replaces anything: two
// different projects can share a name (or slug to the same id).
func handleSaveProject(args map[string]interface{}) (string, error) {
	def, err := projectDefinitionArg(args["definition"])
	if err != nil {
		return "", err
	}
	id, explicit := saveProjectID(def)
	if id != "" {
		def["id"] = id
	}
	var v project.View
	replaced := false
	err = apiRequest("/api/projects", "POST", def, &v, false)
	if err != nil && strings.Contains(err.Error(), "HTTP 409") {
		if !explicit {
			return "", saveProjectConflict(id, existingProjectName(id))
		}
		replaced = true
		err = apiRequest(projectPath(id), "PUT", def, &v, false)
	}
	if err != nil {
		return "", fmt.Errorf("no se pudo guardar el proyecto en Orbit: %w", err)
	}
	return formatSavedProject(v, replaced), nil
}

// saveProjectID returns the id a definition is saved under and whether the caller wrote it (as
// opposed to it being derived from the name).
func saveProjectID(def map[string]interface{}) (string, bool) {
	if id, _ := def["id"].(string); strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id), true
	}
	name, _ := def["name"].(string)
	return project.Slugify(name), false
}

// existingProjectName is the name of project id, or "" when it cannot be read.
func existingProjectName(id string) string {
	var v struct {
		Name string `json:"name"`
	}
	if err := apiRequest(projectPath(id), "GET", nil, &v, false); err != nil {
		return ""
	}
	return v.Name
}

// saveProjectConflict explains why a definition without "id" was not saved over an existing one.
func saveProjectConflict(id, name string) error {
	who := mdCode(id)
	if name != "" {
		who += " («" + mdText(name) + "»)"
	}
	return fmt.Errorf("ya existe el proyecto %s y la definición no trae \"id\", así que no lo reemplacé. "+
		"Para reemplazarlo, envía la definición con \"id\": %q; para crear otro proyecto, usa un id o un nombre distinto", who, id)
}

// projectDefinitionArg accepts the definition as an object or as a JSON string.
func projectDefinitionArg(raw interface{}) (map[string]interface{}, error) {
	switch d := raw.(type) {
	case map[string]interface{}:
		return d, nil
	case string:
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(d), &m); err != nil {
			return nil, fmt.Errorf("'definition' no es un JSON válido: %w", err)
		}
		return m, nil
	}
	return nil, fmt.Errorf("falta 'definition': el objeto JSON del proyecto")
}

// copyStrings copies the string arguments named in fields (tool name -> API name).
func copyStrings(dst, src map[string]interface{}, fields map[string]string) {
	for from, to := range fields {
		if v, ok := src[from].(string); ok {
			dst[to] = v
		}
	}
}

func handleSyncProjectTasks(args map[string]interface{}) (string, error) {
	id, err := requiredString(args, "project_id")
	if err != nil {
		return "", err
	}
	rawTasks, ok := args["tasks"].([]interface{})
	if !ok {
		return "", fmt.Errorf("'tasks' debe ser una lista de tareas")
	}
	items := make([]map[string]interface{}, 0, len(rawTasks))
	for _, raw := range rawTasks {
		in, ok := raw.(map[string]interface{})
		if !ok {
			return "", fmt.Errorf("cada elemento de 'tasks' debe ser un objeto")
		}
		item := map[string]interface{}{}
		copyStrings(item, in, map[string]string{
			"key": "key", "external_id": "externalId", "externalId": "externalId", "status": "status",
			"external_status": "externalStatus", "externalStatus": "externalStatus", "title": "title", "url": "url",
		})
		items = append(items, item)
	}
	var res syncResponse
	if err := apiRequest(projectPath(id, "sync"), "POST", map[string]interface{}{"tasks": items}, &res, false); err != nil {
		return "", fmt.Errorf("no se pudo sincronizar el proyecto %s: %w", id, err)
	}
	return formatSyncResult(id, res), nil
}

type syncResponse struct {
	Results    []project.SyncResult `json:"results"`
	Counts     map[string]int       `json:"counts"`
	ReadyTasks []string             `json:"readyTasks"`
	Totals     project.Counts       `json:"totals"`
}

func handleUpdateProjectTask(args map[string]interface{}) (string, error) {
	id, err := requiredString(args, "project_id")
	if err != nil {
		return "", err
	}
	key, err := requiredString(args, "key")
	if err != nil {
		return "", err
	}
	patch, err := projectTaskPatch(args)
	if err != nil {
		return "", err
	}
	var v project.View
	if err := apiRequest(projectPath(id, "tasks", key), "PATCH", patch, &v, false); err != nil {
		return "", fmt.Errorf("no se pudo actualizar la tarea %s: %w", key, err)
	}
	for _, t := range v.Tasks {
		if strings.EqualFold(t.Key, key) || strings.EqualFold(t.ExternalID, key) {
			return "✓ Tarea actualizada:\n" + formatTaskLine(t) + "\nListas para empezar en el proyecto: " + joinCodes(v.ReadyTasks, "ninguna"), nil
		}
	}
	return "✓ Tarea actualizada.", nil
}

// projectTaskPatch maps the tool arguments to the PATCH body of the API.
func projectTaskPatch(args map[string]interface{}) (map[string]interface{}, error) {
	patch := map[string]interface{}{}
	copyStrings(patch, args, map[string]string{
		"status": "status", "external_status": "externalStatus", "title": "title", "summary": "summary",
		"url": "url", "priority": "priority", "notes": "notes",
	})
	if deps, ok := args["depends_on"].([]interface{}); ok {
		list := make([]string, 0, len(deps))
		for _, d := range deps {
			if s, ok := d.(string); ok {
				list = append(list, s)
			}
		}
		patch["dependsOn"] = list
	}
	clearWait, _ := args["clear_wait"].(bool)
	reason, _ := args["wait_reason"].(string)
	until, _ := args["wait_until"].(string)
	switch {
	case clearWait:
		patch["wait"] = nil
	case strings.TrimSpace(reason) != "" || strings.TrimSpace(until) != "":
		patch["wait"] = map[string]string{"reason": reason, "until": until}
	}
	if len(patch) == 0 {
		return nil, fmt.Errorf("no hay nada que actualizar: envía al menos un campo")
	}
	return patch, nil
}

func handleStartProjectTask(args map[string]interface{}) (string, error) {
	id, err := requiredString(args, "project_id")
	if err != nil {
		return "", err
	}
	key, err := requiredString(args, "key")
	if err != nil {
		return "", err
	}
	body := map[string]interface{}{"spawnSession": true, "sessionRole": "shell", "useSlim": true}
	if v, ok := args["spawn_session"].(bool); ok {
		body["spawnSession"] = v
	}
	if v, ok := args["session_role"].(string); ok && strings.TrimSpace(v) != "" {
		body["sessionRole"] = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := args["use_slim"].(bool); ok {
		body["useSlim"] = v
	}
	var res struct {
		Task   string                 `json:"task"`
		Bubble map[string]interface{} `json:"bubble"`
	}
	if err := apiRequestWithTimeout(projectPath(id, "tasks", key, "bubble"), "POST", body, &res, false, projectStartTimeout); err != nil {
		return "", fmt.Errorf("no se pudo crear la bubble de %s: %w", key, err)
	}
	bb := res.Bubble
	str := func(k string) string { s, _ := bb[k].(string); return s }
	lines := []string{
		fmt.Sprintf("🫧 **Bubble creada para %s**", mdCode(res.Task)),
		"- **ID:** " + mdCode(str("id")),
		"- **Rama:** " + mdCode(str("branch")),
		"- **Ruta:** " + mdCode(str("path")),
		"- **Contexto:** `TASK.md` con el título, resumen y enlace del ticket",
	}
	if meta, ok := bb["metadata"].(map[string]interface{}); ok {
		if sID, ok := meta["session_id"].(string); ok && sID != "" {
			sRole, _ := meta["session_role"].(string)
			if sRole != "" && sRole != "shell" {
				lines = append(lines, fmt.Sprintf("- **Terminal abierta en Orbit:** %s (%s)", bubble.AgentDisplayName(sRole), mdCode(sID)))
			} else {
				lines = append(lines, "- **Terminal abierta en Orbit:** "+mdCode(sID))
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}
