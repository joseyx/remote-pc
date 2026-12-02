package mcp

// ProjectTools are base tools (always available). They are appended to Tools at init so this file
// owns them without touching the catalog literal in tools.go.
var ProjectTools = []Tool{
	{
		Name: "list_projects",
		Description: "Lista los proyectos de Orbit (agrupan el trabajo de un workspace en fases, tareas y dependencias) " +
			"con su progreso, la última sincronización con el tracker externo y cuántas tareas están listas para empezar.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"workspace": map[string]interface{}{
					"type":        "string",
					"description": "Opcional. Solo los proyectos de este workspace (ID de list_workspaces).",
				},
			},
		},
	},
	{
		Name: "get_project",
		Description: "Muestra un proyecto de Orbit: progreso por fase, tareas «Listas para empezar» (pendientes, con sus " +
			"dependencias hechas, sin espera activa y todavía sin bubble), las bloqueadas o en espera y la tabla de tareas con su bubble " +
			"(worktree) si ya existe. Úsala para decidir qué tarea arrancar.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"project_id": map[string]interface{}{
					"type":        "string",
					"description": "ID del proyecto (el que muestra list_projects).",
				},
			},
			"required": []string{"project_id"},
		},
	},
	{
		Name: "save_project",
		Description: "Crea un proyecto en Orbit o reemplaza su definición completa a partir de un JSON (la importación inicial " +
			"desde el tracker externo, o una reimportación). Para reemplazar uno existente, la definición debe traer su " +
			"\"id\"; sin id se deriva del nombre y, si ese id ya existe, no se toca nada y se avisa. Estructura: {id?, workspace, name, shortName?, " +
			"color?: \"#rrggbb\", description?, url?, " +
			"phases:[{id, name, order?, branchPrefix: \"hotfix\"|\"feature\"|\"\", baseBranch?, exitCriteria?:[]}], " +
			"tasks:[{key, externalId?, title, summary?, phaseId, external?, dependsOn?:[keys o externalIds], status?, " +
			"externalStatus?, priority?, complexity?, url?, wait?:{reason, until?: YYYY-MM-DD}, notes?}]}. " +
			"status es pending|in_progress|review|done|blocked. Una fase con branchPrefix \"hotfix\" debe indicar " +
			"baseBranch (la rama de producción). Las dependencias no pueden formar ciclos. Una tarea sin externalId " +
			"necesita una key de al menos 3 caracteres (nombra su rama). Una tarea external=true es una dependencia fuera del " +
			"proyecto (sin fase, no cuenta en el progreso). shortName (nombre corto) y color identifican al proyecto en " +
			"la barra lateral del Cockpit; sin color se usa uno estable derivado del id. Al reimportar, las tareas que ya " +
			"existían conservan su espera (wait) y sus notas si el JSON no las trae, y su estado si omites status; el " +
			"proyecto conserva su color y su nombre corto si no vienen.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"definition": map[string]interface{}{
					"type":        "object",
					"description": "Definición completa del proyecto (objeto JSON con la estructura descrita). Sin id, se deriva del nombre.",
				},
			},
			"required": []string{"definition"},
		},
	},
	{
		Name: "sync_project_tasks",
		Description: "Sincroniza los estados de las tareas de un proyecto de Orbit con el tracker externo del equipo (la fuente " +
			"de verdad). Orbit no se conecta al tracker: tú haces de puente. Lee las tareas del tracker con tu propio " +
			"conector, traduce cada estado a pending|in_progress|review|done|blocked y envía la etiqueta original del " +
			"tracker en external_status (solo se muestra). Identifica cada tarea por key o por external_id (el ticket). " +
			"Devuelve por tarea updated, not_found o invalid, y las tareas que quedaron listas para empezar.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"project_id": map[string]interface{}{
					"type":        "string",
					"description": "ID del proyecto.",
				},
				"tasks": map[string]interface{}{
					"type":        "array",
					"description": "Tareas leídas del tracker.",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"key":             map[string]interface{}{"type": "string", "description": "Clave de la tarea en el proyecto (o usa external_id)."},
							"external_id":     map[string]interface{}{"type": "string", "description": "ID del ticket en el tracker (alternativa a key)."},
							"status":          map[string]interface{}{"type": "string", "enum": []string{"pending", "in_progress", "review", "done", "blocked"}, "description": "Estado normalizado."},
							"external_status": map[string]interface{}{"type": "string", "description": "Etiqueta original del estado en el tracker."},
							"title":           map[string]interface{}{"type": "string", "description": "Opcional. Título actualizado."},
							"url":             map[string]interface{}{"type": "string", "description": "Opcional. Enlace http(s) al ticket."},
						},
					},
				},
			},
			"required": []string{"project_id", "tasks"},
		},
	},
	{
		Name: "update_project_task",
		Description: "Actualiza una tarea de un proyecto de Orbit: estado, etiqueta del tracker, título, resumen, enlace, " +
			"prioridad, dependencias, notas locales o una espera (motivo y fecha opcional hasta la que la tarea no está lista). " +
			"Solo cambia los campos que envíes.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"project_id":      map[string]interface{}{"type": "string", "description": "ID del proyecto."},
				"key":             map[string]interface{}{"type": "string", "description": "Clave de la tarea (o su external_id)."},
				"status":          map[string]interface{}{"type": "string", "enum": []string{"pending", "in_progress", "review", "done", "blocked"}, "description": "Nuevo estado normalizado."},
				"external_status": map[string]interface{}{"type": "string", "description": "Etiqueta original del tracker."},
				"title":           map[string]interface{}{"type": "string", "description": "Nuevo título."},
				"summary":         map[string]interface{}{"type": "string", "description": "Nuevo resumen."},
				"url":             map[string]interface{}{"type": "string", "description": "Enlace http(s) al ticket."},
				"priority":        map[string]interface{}{"type": "string", "description": "Prioridad (p. ej. P0 a P3)."},
				"notes":           map[string]interface{}{"type": "string", "description": "Notas locales de Orbit (nunca vienen del tracker)."},
				"depends_on": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Reemplaza las dependencias (keys o external_ids).",
				},
				"wait_reason": map[string]interface{}{"type": "string", "description": "Pone la tarea en espera con este motivo."},
				"wait_until":  map[string]interface{}{"type": "string", "description": "Opcional, con wait_reason: fecha YYYY-MM-DD hasta la que dura la espera."},
				"clear_wait":  map[string]interface{}{"type": "boolean", "description": "true quita la espera."},
			},
			"required": []string{"project_id", "key"},
		},
	},
	{
		Name: "start_project_task",
		Description: "Crea la bubble (git worktree) de una tarea de un proyecto en su workspace, con el prefijo de rama " +
			"(hotfix/feature) y la rama base de su fase, y un TASK.md con el título, resumen y enlace del ticket. " +
			"Falla si la tarea ya tiene bubble o es externa.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"project_id":    map[string]interface{}{"type": "string", "description": "ID del proyecto."},
				"key":           map[string]interface{}{"type": "string", "description": "Clave de la tarea (o su external_id)."},
				"spawn_session": map[string]interface{}{"type": "boolean", "description": "Abrir una terminal en la nueva bubble (por defecto true)."},
				"session_role":  map[string]interface{}{"type": "string", "enum": []string{"claude", "agy", "agent", "shell"}, "description": "'agent' inicia el agente IA permitido por defecto del workspace; 'claude' o 'agy' el agente indicado si está habilitado; 'shell' (por defecto) una terminal limpia."},
				"use_slim":      map[string]interface{}{"type": "boolean", "description": "Solo para workspaces que clonan una base de datos semilla: usar la semilla ligera (por defecto true)."},
			},
			"required": []string{"project_id", "key"},
		},
	},
}

func init() {
	Tools = append(Tools, ProjectTools...)
}
