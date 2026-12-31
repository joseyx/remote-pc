# Changelog 📋

Todos los cambios notables en este proyecto serán documentados en este archivo.
El formato se basa en [Keep a Changelog](https://keepachangelog.com/es-ES/1.0.0/) y sigue [Semantic Versioning](https://semver.org/lang/es/).

## [2.0.0-alpha.2] - 2026-12-30

Corrección de la fase 1 de Orbit 2.0 (#119).

### 🐛 Correcciones (Bug Fixes)
- **Abrir un bubble ya no marca la terminal como trabajando** (#135, #136): al mostrar una terminal, el Cockpit y el teléfono ajustan su tamaño, y ConPTY repinta toda la pantalla aunque el tamaño no cambie. Orbit contaba ese repintado como salida del programa, así que una terminal quieta pasaba a "Trabajando · escribiendo en la terminal" al abrir su bubble, y sin hooks también descartaba el reporte "terminó" o devolvía a "trabajando" un agente que esperaba un permiso. Ahora el repintado que sigue a un cambio de tamaño no cuenta como actividad; la salida que llega después de una pausa, o la de un programa que escribe sin parar, sí cuenta.

---

## [2.0.0-alpha.1] - 2026-12-30

Primera versión preliminar de **Orbit 2.0**, la fase 1 del épico #123 ("Ver cada agente"): Orbit sabe qué hace cada agente de IA y lo muestra en el Cockpit y en el teléfono. Es una alpha: la fase cierra tras una semana de uso diario en Brif en la que los estados coincidan con lo que muestra la terminal (#119).

### ✨ Nuevas Funcionalidades (Features)
- **Estado de cada agente** (#125, #126): cada terminal de agente está en uno de seis estados: trabajando, te necesita, esperando, trabado (15 min sin avances), terminó y sin agente.
  - La tarjeta de cada bubble muestra el estado, su detalle y el tiempo en él, en vivo por `/ws/events` (por ejemplo "🚀 Trabajando · usando run_command · 10 s"). Con varios agentes muestra el que más te necesita.
  - `/api/sessions` trae en cada terminal su estado, desde cuándo y por qué, además de `activityState` y `lastOutputAt`.
- **Hook de Antigravity CLI** (#125): `orbit hook agy` recibe los eventos de agy (inicio, turnos, herramientas y fin de turno). Nunca guarda argumentos ni resultados de herramientas, ni el texto del usuario. `orbit setup-hooks` lo instala.
- **Permisos de agy y modo auto** (#127): la tarjeta pasa a "Te necesita" cuando agy espera un permiso o hace una pregunta, y Orbit abre agy en modo auto para que pregunte lo menos posible.
- **Hook de Claude Code** (#128): `orbit hook claude` lee los hooks de Claude Code, así que sus terminales muestran su estado exacto, incluidos sus avisos de permisos. `orbit setup-hooks claude` lo agrega a `~/.claude/settings.json` sin tocar el resto de tu configuración.
- **`report_status`** (#129, #130): nueva herramienta MCP con la que el agente reporta `working`, `blocked` o `done` con una línea de resumen, que su tarjeta muestra. `orbit setup-mcp` registra el MCP de Orbit en Antigravity CLI, y dentro de una terminal de Orbit el servidor les pide a los agentes que reporten.
- **Avisos en Android** (#132): la app avisa en el teléfono cuando un agente te necesita, se traba, termina su tarea o termina su turno (Settings → **Agent alerts**). Un servicio en primer plano mantiene la conexión con la PC, sin nube, y al tocar el aviso se abre la terminal del agente.

### 🐛 Correcciones (Bug Fixes)
- **Comandos de agy en segundo plano** (#131): mientras agy corre un comando largo, la tarjeta dice "Trabajando · tarea en segundo plano" en vez de "Esperando".
- **Inicio de sesión de Claude** (#132): arrancar, retomar o limpiar (`/clear`) una sesión de Claude Code ya no cuenta como un turno terminado (razón `hook_session_start`, "lista para empezar"), ni vuelve a mostrar como terminado el reporte del turno anterior.
- **Versiones preliminares:** el actualizador ordena una versión preliminar antes de su versión final (2.0.0-alpha.1 < 2.0.0-beta.1 < 2.0.0), así que esta alpha recibirá la beta y la 2.0.0. El instalador también compila con una versión preliminar.

### 📚 Documentación
- **Diseño de Orbit 2.0** (#124): `docs/orbit-2.0/README.md` describe el modelo de estados y las fases del épico #123.

---

## [1.15.0] - 2026-12-04

### 🐛 Correcciones (Bug Fixes)
- **Windows Defender ponía Orbit en cuarentena como troyano** (#116, #115): el modelo de machine learning de Defender lo detectaba como `Trojan:Win32/Bearfoos.A!ml` (un falso positivo), lo ponía en cuarentena y cerraba Orbit con todas sus terminales. Esta versión quita del binario los rasgos que lo hacían parecer malware. Sin firma de código, Defender todavía puede volver a marcarlo; para tu propia PC, agrega una exclusión.
  - **Autoarranque sin VBScript:** nuevo `orbitw.exe`, un lanzador sin ventana que arranca `orbit.exe` al iniciar sesión. Sustituye a `wscript.exe` + `orbit-daemon.vbs`. Al arrancar, Orbit cambia solo la entrada de autoarranque de versiones anteriores, únicamente si apunta a su mismo ejecutable.
  - **Icono e información de versión:** `orbit.exe`, `orbitw.exe` y `Orbit-Setup.exe` ahora indican producto, versión y copyright (generados con `go-winres` en `scripts/build-windows.ps1`, que usan el instalador, CI y release).
  - **Accesos directos sin PowerShell oculto:** `orbit install` crea el acceso directo del escritorio con el objeto COM del Shell.
- **El desinstalador quita el autoarranque** (#116): antes dejaba la entrada `OrbitDaemon` en la clave Run. `orbit service stop`/`restart` y el desinstalador ahora solo detienen Orbit, nunca otro programa que use el mismo puerto.
- **El actualizador rechaza archivos corruptos** (#116): una entrada del zip con checksum incorrecto hacía que se instalara un binario dañado. Ahora la actualización falla sin tocar ningún ejecutable, y `orbitw.exe` se escribe primero en un archivo temporal para no dejarlo a medias.

---

## [1.14.0] - 2026-12-02

### ✨ Nuevas Funcionalidades (Features)
- **Notas personales** (#109, #108): un lugar en Orbit para tips, comandos y lecciones que conviene recordar entre proyectos, donde también escriben los agentes.
  - Pestaña **💡 Notas** en el Cockpit: lista con buscador (sin distinguir mayúsculas ni tildes), filtro por etiquetas, vista Markdown y editor (`Ctrl+S` guarda, `Esc` cancela). Un botón en la cabecera y la paleta `Ctrl+K` la abren aunque no haya una bubble seleccionada.
  - Cada nota es un `.md` en `data/notes/` con `title`, `tags`, `created` y `updated` en el front matter. Los `.md` escritos a mano también se listan, y borrar mueve el archivo a `data/notes/.papelera/`.
  - Nuevas herramientas MCP: `list_notes`, `get_note`, `save_note` (no duplica títulos) y `append_note` (suma un tip sin tocar lo demás y crea la nota si no existe). El catálogo base pasa a 27 herramientas.
  - Si un agente cambia la nota que estás editando, el editor lo avisa al momento y al guardar eliges qué versión queda (API `/api/notes` con `baseHash` → `409`, aviso `notes` en `/ws/events`).

---

## [1.13.0] - 2026-12-02

### ✨ Nuevas Funcionalidades (Features)
- **Agentes IA configurables por workspace** (#103, #104): permite restringir qué agentes CLI (**Claude Code** `claude` y/o **Antigravity CLI** `agy`, o ninguno para solo Shell) están habilitados en cada workspace.
  - Nuevo campo `allowedAgents` en `WorkspaceInfo` con persistencia en `workspaces.json` y retrocompatibilidad para configuraciones previas.
  - Defaults de semilla/migración: **Aditum** solo `claude`, **Brif** solo `agy`, **General** ambos.
  - Validación en API (`POST /api/sessions`, `POST /api/bubbles`, `POST /api/projects/{id}/tasks/{key}/bubble`) que bloquea con `403 Forbidden` cualquier intento de lanzar un agente deshabilitado (validando rol y comando por separado), soporte de `sessionRole: "agy"` y `"agent"`, y defaults de handoff alineados al workspace.
  - Herramientas MCP actualizadas (`list_workspaces`, `create_workspace_bubble`, `start_project_task`) para informar agentes permitidos y aceptar `claude`, `agy`, `agent` o `shell`.
  - Cockpit UI: checkboxes de **Agentes IA Permitidos** y badges en **Gestionar Workspaces**, más ocultamiento y validación contextual en barra de terminal, estado vacío, paleta de comandos (`Ctrl+K`) y modal de Handoff.

### 🔧 Mantenimiento (Chore)
- **CI sin runner `macos-latest`** (#106): se elimina el runner `macos-latest` del workflow de pruebas por sus largos tiempos de espera en cola; la compilación para macOS (`darwin/arm64` y `darwin/amd64`) se mantiene cubierta en `Cross-Compilation Matrix` y `release.yml`.
- **PRs de release sin issue obligatorio** (#106): `validate-pr.yml` ya no exige un issue vinculado en PRs de release (`develop` → `main` o `chore/release-*` → `develop`), manteniendo la validación de descripción y de issues referenciados.

---

## [1.12.2] - 2026-11-30

### ✨ Nuevas Funcionalidades (Features)
- **«Buscar actualización» en el menú Sistema** (#99, #98): la opción estaba en el pie del monitor de recursos, donde nadie la buscaba.
  - Nueva opción «⬆️ Buscar actualización» en «Sistema», junto a Diagnóstico y Plugins. Muestra la versión actual («Orbit vX · al día») y al hacer clic busca en el momento: abre la ventana de actualización o avisa que ya está al día.
  - Con una versión nueva disponible, la opción muestra «vX disponible» con la etiqueta «NUEVA» y el botón «Sistema» lleva un punto azul. El botón azul del encabezado se mantiene.
  - El monitor de recursos deja de tener «Buscar actualización» y «Doctor» (este ya está en «Sistema»).

---

## [1.12.1] - 2026-11-30

### 🐛 Correcciones (Bug Fixes)
- **La actualización fallaba en Windows con «Access is denied»** (#94, #93): el actualizador siempre respaldaba el ejecutable como `orbit.exe.old`, y el respaldo de la actualización anterior seguía en uso por las terminales (que sobreviven a los reinicios de Orbit) o por sesiones de agentes abiertas antes de esa actualización.
  - Si `orbit.exe.old` sigue en uso, el respaldo toma un nombre único `orbit.exe.<n>.old`. Lo mismo para `remotepc-server.exe`.
  - Al arrancar, Orbit borra los respaldos `.old` que ya estén libres y deja los que siguen en uso para un arranque posterior.
  - El arreglo actúa desde esta versión: para pasar de v1.12.0 a v1.12.1 todavía corre el actualizador anterior. Si falla, renombra el `orbit.exe.old` en uso y vuelve a buscar la actualización.

---

## [1.12.0] - 2026-11-30

### ✨ Nuevas Funcionalidades (Features)
- **Ficha de la tarea en cada bubble** (#89, #88): nueva pestaña «📋 Tarea», junto a Terminales, para no perder el hilo de lo que se hace en cada bubble.
  - Se guarda en el `TASK.md` del worktree, el mismo archivo que lee el agente que trabaja en la bubble. Orbit lo excluye de Git en `.git/info/exclude`.
  - Muestra la descripción, los criterios con casillas que se marcan desde la ficha, el último handoff de la bubble, las notas de trabajo y los enlaces al ticket (línea «Ticket:» o «Notion:») y al PR.
  - Edición del archivo completo y notas con guardado propio. Si el archivo no existe, se crea con el encabezado de la bubble.
  - Cada cambio lleva la versión desde la que se hizo: si el agente u otra ventana guardó antes, Orbit avisa en vez de pisarlo. La ficha se actualiza sola con el aviso en vivo `taskdoc`.
  - El Markdown se muestra con el HTML escapado y solo enlaces `http(s)` y `mailto`.
  - API `GET/PUT /api/bubbles/{id}/task`, `PATCH …/task/sections/{description|criteria|notes}` y `POST …/task/checkboxes/{i}`.
  - MCP: `get_bubble_task` y `update_bubble_task` (23 tools base). El agente trae la descripción y los criterios del tracker; al reimportar los criterios se conservan los ya marcados.

### 🐛 Correcciones (Bug Fixes)
- **La VPN de Windscribe aparecía siempre «Desconectada»** (#87, #86): Windscribe 2.x cambió la salida de `windscribe-cli status`. Orbit entiende el formato nuevo y el anterior.
  - La salida del CLI se lee completa y un CLI que no responde da error en vez de una salida vacía.
  - Nuevos estados «Desconectando» (bloquea el botón como «Conectando») y «Error» con su motivo, en el Cockpit y en la app de Android.
  - Las consultas de estado ya no esperan a que el CLI responda: sirven el último estado conocido.

---

## [1.11.0] - 2026-11-30

### ✨ Nuevas Funcionalidades (Features)
- **Proyectos con fases, dependencias y tareas listas para empezar** (#78, #77): nuevo nivel Workspace → Proyecto → Fases → Tareas → bubble.
  - El tracker del equipo sigue siendo la fuente de verdad. Orbit agrega dependencias, esperas con motivo y fecha, qué tareas están listas y el enlace con su bubble.
  - Botón `🗂️ Proyectos` con el número de tareas listas. Abre un panel con:
    - progreso general y por fase, «Listas para empezar», fases plegables y tareas externas;
    - edición rápida del estado y las esperas;
    - chip de la bubble (●DEV si corre) o «▶ Crear bubble», que confirma la rama antes de crearla.
  - Cada tarea se enlaza sola con su bubble por el ID del ticket como palabra completa en la rama. Sin ID, se usa la clave como segmento completo.
  - Ramas desde la fase: `hotfix/` o `feature/` (en Brif, `fix/` y `feat/`) y su rama base. Una fase hotfix exige rama base. Nuevo campo opcional `branchPrefix` al crear bubbles.
  - Validación del proyecto:
    - no está lista una tarea con dependencias desconocidas o que ya tiene bubble;
    - se rechazan los ciclos de dependencias;
    - `save_project` solo reemplaza un proyecto con `id` explícito.
  - API `/api/projects`, datos en `data/projects.json` y aviso en vivo `projects`.
  - MCP: `list_projects`, `get_project`, `save_project`, `sync_project_tasks`, `update_project_task` y `start_project_task`. Un agente hace de puente con el tracker.
- **Proyectos en la barra lateral y barra redimensionable** (#78):
  - Chip del proyecto (color, nombre corto y fase) en cada bubble enlazada.
  - Botón «🗂️ Agrupar por proyecto», con secciones plegables, combinable con el orden A-Z, Prioridad, Estado o Manual.
  - `color` y `shortName` opcionales por proyecto.
  - Separación entre tarjetas.
  - La barra lateral se redimensiona arrastrando su borde (240–640 px). Por debajo de 160 px se oculta, y el botón del encabezado la reabre al ancho anterior.
  - El botón de repositorios pasa a llamarse `⚙️ Workspaces`.
- **Estado «🔀 PR abierta»** (#80, #79): entre «Pendiente de entrega» y «Finalizada», para las bubbles cuyo PR espera revisión.
  - Los estados se validan en un solo lugar: un estado mal escrito devuelve error en vez de guardarse como «Sin estado».
  - El selector de estado mide su alto real y ya no se sale de la pantalla.
- **PRs de GitHub en las bubbles** (#82, #81): nuevo plugin `github_prs`, apagado por defecto. Usa la sesión de `gh auth login` y no guarda tokens.
  - Badge «🔀 #N» en la tarjeta y el encabezado, con color por estado y enlace al PR.
  - Una consulta GraphQL por repositorio cada 10 min (mínimo 5). Omite las ramas base y de larga vida.
  - Opción «Mover el estado de la bubble según sus PRs»:
    - con un PR abierto pasa a «PR abierta»;
    - desde «PR abierta» pasa a «Finalizada» cuando no queda ninguno abierto y al menos uno está mergeado;
    - nunca retrocede y respeta los cambios manuales.
  - `GET /api/github/prs`, `POST /api/github/prs/refresh`, aviso `github`, entrada en la paleta y tool MCP `get_bubble_prs`.

### 🐛 Correcciones (Bug Fixes)
- **Bubble equivocada al detectarla por carpeta** (#76, #75): los handoffs y el contexto guardados desde un worktree hermano (`/work/app-feature-x`) quedaban en la bubble raíz (`/work/app`). Ahora gana la bubble que contiene la carpeta, la más específica. `start_project_server` compara rutas con la misma regla.
- **«▶ Retomar» y «🌙 Handoff» no seleccionaban la bubble** (#76): el calendario pasaba el objeto en vez del id.

---

## [1.10.0] - 2026-11-27

### ✨ Nuevas Funcionalidades (Features)
- **Bandeja de ClickUp en el Cockpit** (#68, #67): las menciones de ClickUp dejan la nota diaria y pasan a una bandeja propia, visible desde cualquier bubble o pestaña.
  - Botón `💬 ClickUp` en el encabezado con el número de pendientes, que abre un panel lateral con pestañas «Pendientes» y «Todas» (últimos 30 días), agrupado por día.
  - Cada mensaje enlaza al comentario dentro de su hilo y se marca como atendido (o se devuelve a pendiente). Una mención también se resuelve sola cuando el usuario responde en ese hilo, aunque la tarea no sea suya.
  - «⏪ 3 días» vuelve a revisar las últimas 72 horas para recuperar lo que haya quedado fuera, sin repetir nada. La primera revisión al activar el plugin ahora mira 72 horas en vez de 24.
  - Los pendientes se conservan hasta resolverse; los resueltos, 30 días.
  - La nota diaria pasa a ser opcional: campo «Agregarlas también a la nota diaria» del plugin, apagado por defecto.
  - API: `POST /api/clickup/mentions/{id}/done` y `POST /api/clickup/poll` con `lookback_hours`. MCP: `get_clickup_mentions` devuelve toda la bandeja con IDs y la nueva tool `mark_clickup_mention_done` marca desde un agente.

---

## [1.9.0] - 2026-11-27

### ✨ Nuevas Funcionalidades (Features)
- **Menciones de ClickUp en la nota diaria y el Cockpit** (#63, #62): nuevo plugin `clickup` (token personal de ClickUp, workspace opcional e intervalo en minutos). Con el plugin activo, el daemon revisa ClickUp cada 20 min (mínimo 5) y convierte en pendientes de la nota del día los comentarios dirigidos al usuario.
  - Cuentan las etiquetas al usuario (incluidos los comentarios asignados a él), las respuestas en hilos donde participó y los comentarios en sus tickets. Los suyos y los de automatizaciones no cuentan.
  - Cada pendiente enlaza a la tarea, cita el comentario y lleva un marcador oculto (`<!-- clickup:ID -->`), así que ninguno se repite. Los que el usuario ya respondió en el mismo hilo se guardan pero no se anuncian.
  - El Cockpit avisa con un toast, un sonido y una notificación del navegador, y recarga la nota del día. Si la nota se está editando, guardar conserva los pendientes que llegaron mientras tanto.
  - `GET /api/clickup/mentions` y `POST /api/clickup/poll` para consultar o forzar una revisión. La tool MCP `get_clickup_mentions` está disponible mientras el plugin esté activo y acepta `refresh` para revisar en el momento.
  - Respeta el límite de la API de ClickUp (una petición cada 700 ms), solo vuelve a leer un hilo si cambió su número de respuestas y retoma en la siguiente revisión lo que una deja a medias (tareas, páginas de comentarios o pendientes que no se pudieron escribir).

### 🐛 Correcciones (Bug Fixes)
- **Nota diaria:** la casilla vacía de la plantilla (`- [ ] `) ahora se reemplaza al agregar el primer pendiente. Agregar o anexar a la nota se hace bajo un solo lock, y una nota que existe pero no se puede leer ya no se sobrescribe.
- **Calendario:** no deja guardar si la nota del día seleccionado no terminó de cargar, para no sobrescribirla con la de otro día.

---

## [1.8.3] - 2026-11-11

### 🐛 Correcciones (Bug Fixes)
- **Bubbles y terminales cambiadas fuera de la página aparecen al instante** (#58, #57): antes, una bubble creada o modificada por un agente vía MCP (`create_workspace_bubble`, `update_workspace_bubble`), por otra pestaña o por la app Android no aparecía en el Cockpit hasta recargar.
  - Nuevo canal `/ws/events` (autenticado con el token): el daemon avisa `bubbles`, `sessions` o `workspaces` cuando cambia esa lista (creación, borrado, renombrado, status, prioridad, servidor dev, salida de una terminal). Los avisos no llevan datos y nunca se envían por la salida de las terminales.
  - Los avisos de una ráfaga se agrupan en una ventana de 100 ms. Sin páginas conectadas el daemon no hace ningún trabajo extra.
  - La página vuelve a pedir solo la lista afectada y solo redibuja si cambió. Los cambios se ven en ~110 ms (~200 ms para workspaces). Con la página inactiva no hay redibujados.
  - Si el canal se cae, la página se reconecta con backoff de 1 s a 10 s, se pone al día al reconectar y, mientras tanto, el polling consulta las bubbles. Con el canal activo, el polling solo las vuelve a consultar cada 15 s como respaldo.
  - Un aviso durante el arrastre de una bubble ya no cancela el reordenamiento: el sidebar se actualiza al soltar.
  - Las respuestas viejas que llegan tarde se descartan para no pisar una lista más nueva.
  - Los renombrados de terminal hechos desde otra pestaña, dispositivo o agente se muestran, y un renombrado local que el servidor aún no aplicó se conserva.
  - Si se borra desde fuera la bubble abierta, su panel se cierra y se muestra la vista vacía. Al borrar una bubble, el aviso sale sin esperar la limpieza del worktree.

---

## [1.8.2] - 2026-11-10

### ⚡ Optimización y Rendimiento (Performance)
- **Lag intermitente de la UI y del tecleo en terminales** (#52, #53):
  - Los overlays de modales cerrados (`.modal-overlay`) pasan a `visibility: hidden` después del fade-out. Antes quedaban con `opacity: 0` y `backdrop-filter: blur(4px)`, y Chromium seguía recomponiendo 16 capas a pantalla completa en cada repintado de la terminal.
  - El pulso del indicador de terminal activa (`pulseGlow`) se repite 3 veces en vez de `infinite`.
  - La terminal Quake ya no se pinta mientras está cerrada y se desliza con `transform` en lugar de `top`. Se eliminaron los desenfoques invisibles del panel de stats y de los selectores, y el `translateZ(0)` de cada `.bubble-card`.
  - El historial que se reenvía a un cliente WebSocket nuevo queda limitado a **512 KB**. Antes se reenviaban los 2 MB del ring buffer en cada cambio de terminal, y el eco del tecleo quedaba en cola detrás de ese parseo.
  - Un único mecanismo de reconexión de terminales (`scheduleTerminalReconnect`) con backoff exponencial de 1 s a 10 s. El polling de sesiones ya no reconstruye xterm ni cambia al usuario a la pestaña Terminal.
  - El divisor del split actualiza el layout una vez por frame, y `fit()` y el resize del PTY solo se ejecutan al detenerse o al soltar.
  - `WriteInput` y `Resize` ya no retienen el lock de la sesión durante I/O bloqueante del PTY. `SaveState` serializa y escribe el archivo de estado después de liberar el lock del manager.
  - El iframe de Preview se descarga al salir de su pestaña y el polling de stats se pausa con la página oculta.
- **Worker PTY y transporte** (#49):
  - Recorte por bloques del ring buffer del worker, retransmisión de la salida antes de actualizar el backlog, escritura atómica de frames IPC y lectura sin locks en `RemotePTY.Read`.
  - Las pulsaciones de teclado se envían como frames binarios por WebSocket, sin `JSON.stringify` ni `json.Unmarshal`.

### 🐛 Correcciones (Bug Fixes)
- **Modos de terminal preservados al reproducir historial** (#52): el ring buffer rastrea los modos DEC privados y `Tail()` antepone las secuencias que los restauran. El pegado delimitado (`?2004h`), el cursor oculto, la pantalla alternativa y el mouse se conservan al volver a una sesión larga o tras reiniciar el daemon. Antes, pegar varias líneas en Claude Code podía enviar cada salto de línea como un Enter.
- **Terminal Quake con F12 / Ctrl+`** desde dentro de una terminal: xterm consumía la tecla y el atajo global nunca se ejecutaba (#52).
- **Paleta Ctrl+K** visible otra vez: se abría con opacidad 0 y capturaba el foco (#52).
- **Borrado de worktrees en workspaces multi-repo**: se resuelve el repo git real del worktree y la UI ya no se cuelga (#50).

---

## [1.8.1] - 2026-11-09

### 🐛 Correcciones (Bug Fixes)
- **Eliminación del Espacio Vacío Bajo el Sidebar**:
  - Corrección de `#command-palette-modal` en `modals.css` e `index.html` configurándolo con `position: fixed; inset: 0; z-index: 10000; display: none;`, eliminándolo del flujo del layout flexbox del `body` para que el contenedor principal y el sidebar se extiendan de forma continua y completa hasta el borde inferior de la ventana.
- **Segmented Control y Visualización de Opciones de Orden**:
  - Reemplazo de la barra de ordenamiento en el sidebar por un *segmented control* uniforme (`flex: 1`, `min-width: 0`), eliminando el texto estático `Orden:` redundante y ajustando el espaciado para que `A-Z`, `Prioridad`, `Estado` y `Manual` se muestren completos sin recorte ni desbordamiento.
  - Inclusión de atributos de accesibilidad `role="group"` y `aria-label="Criterio de ordenamiento de tareas"`.

### ⚡ Optimización y Rendimiento (Performance)
- **Scroll del Sidebar a 60 FPS con Aceleración por GPU**:
  - Incorporación de `contain: content;`, `overscroll-behavior-y: contain;` y `will-change: scroll-position;` en `.bubble-list`.
  - Acotación de transiciones en `.bubble-card` a propiedades específicas (`background-color`, `border-color`, `transform`, `box-shadow`) junto con contención de layout (`contain: layout style;`) y aceleración `transform: translateZ(0)`, eliminando tirones y reflows del hilo principal al desplazar el cursor sobre las tarjetas.

---

## [1.8.0] - 2026-11-09

### ✨ Nuevas Funcionalidades (Features)
- **Zero-Downtime Terminal Resilience (PTY Host Desacoplado)**:
  - Las terminales interactivas (sesiones de Claude Code, servidores de desarrollo, scripts) ahora se ejecutan en procesos workers desacoplados (`CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS`), completamente aislados del ciclo de vida del servidor web de Orbit.
  - Al actualizar Orbit (`orbit update`) o reiniciar el servicio, el servidor ejecuta un `DetachAllPTYs()` para desconectar los sockets sin matar los procesos hijos.
  - Al iniciar la nueva versión de Orbit, `RestoreSessions()` detecta los sockets activos y reconecta las terminales intactas preservando sus PIDs y estado en memoria.
  - Protocolo de transporte binario framed (`[tipo: 1B][longitud: 4B][payload]`) sobre sockets de dominio UNIX nativos de Windows (`AF_UNIX`).
  - Ring buffer circular en memoria de **2 MB** por terminal para retener y reproducir el scrollback generado mientras el servidor o el cliente web están desconectados.
- **Hot Web Assets Reloading (Actualización de Frontend sin Reinicio)**:
  - Nuevo comando CLI `orbit extract-static` para volcar los assets compilados de la interfaz en disco (`%LOCALAPPDATA%\Orbit\static`).
  - El servidor web prioriza los recursos estáticos en disco con fallback al binario compilado (`embed.FS`), permitiendo aplicar cambios de UI y estilos en caliente sin reiniciar el servicio backend.

### ⚡ Optimización y Rendimiento (Performance)
- **Optimizaciones en Buffer de Terminal y Persistencia Asíncrona**:
  - Implementación de recorte por lotes (*batch trimming* con headroom) en el ring buffer de sesiones, eliminando reasignaciones masivas de 512 KB por cada tecla o caracter recibido (benchmark ~12.8 ns/op).
  - Serialización ágil del estado de sesiones (`sessions_state.json`), limitando el historial persistido a 64 KB por terminal y desacoplando el guardado a segundo plano.
  - Serialización con exclusión mutua dedicada (`saveMu`) y nombres de archivo temporales únicos por nanosegundo para eliminar colisiones de bloqueo de archivos en Windows.
- **Renderizado Gráfico Acelerado por Canvas en Web UI**:
  - Integración de `xterm-addon-canvas.js` para renderizar el texto y los cursores de la terminal directamente en el lienzo Canvas con aceleración por GPU, reduciendo el consumo de CPU y la latencia visual.
- **Reducción de Spawning y Consultas del Sistema**:
  - Caché de 25 segundos para consultas de estado de Windscribe CLI, eliminando la creación continua de subprocesos en bucles de polling.
  - Caché de 30 segundos para detección de IPs locales y ejecución en paralelo de chequeos de salud de servicios con timeout de 40 ms.

### 🐛 Correcciones (Bug Fixes)
- **Responsive en Barra de Herramientas del Sidebar (`bubbles-sort-bar`)**:
  - Corrección de desbordamiento visual (`overflow: hidden` y `flex-wrap`) en los botones de ordenamiento y toggle de layout (grid/compact), evitando que los controles queden cortados en anchos de panel reducidos.

---

## [1.7.0] - 2026-11-05

### ✨ Nuevas Funcionalidades (Features)
- **Gestión de Estados de Ciclo de Vida para Tareas (Bubbles)**:
  - Soporte para clasificar tareas en Orbit según su estado: `⚡ En curso` (`in_progress`), `⏳ Pendiente` (`pending`), `📥 En cola` (`queued`), `🚀 Entrega / PR` (`review`) y `✅ Finalizada` (`done`).
  - Badges interactivos en las tarjetas de tareas con picker desplegable en un clic para actualizar el estado instantáneamente.
  - Nuevo chip de ordenamiento `Estado` en el dashboard web para agrupar y ordenar las tareas por su fase de ciclo de vida.
  - Selector de estado inicial en el modal de creación de tareas (`wizard-task-status`).
- **Feedback Visual Inmediato al Eliminar Worktrees**:
  - Estado de carga reactivo con spinner animado en el botón de confirmación y bloqueo de acciones concurrentes.
  - Atenuación visual inmediata de la tarjeta del bubble (`.bubble-card.is-deleting`) con indicador `🗑️ Eliminando...`.
  - Notificaciones toast de estado (`info` en progreso, `success` al completar, `error` si falla).
- **Herramientas de Gestión de Ciclo de Vida en MCP**:
  - Nueva herramienta MCP `update_workspace_bubble` que permite a agentes autónomos (Claude Code, Antigravity) actualizar el estado de ciclo de vida o la prioridad Notion de una tarea.
  - Auto-detección inteligente del bubble basada en el directorio de trabajo actual (`cwd`).
  - Parámetro `task_status` en `create_workspace_bubble` para asignar el estado inicial.
  - Información de estado y prioridad visible en `list_workspace_bubbles` y `get_bubble_context`.

### 🐛 Correcciones (Bug Fixes)
- **Resolución Robusta de Rutas en Eliminación de Worktrees**:
  - Corrección en `Manager.removeBubbleDirectory` pasando la ruta normalizada del worktree (`filepath.ToSlash(b.Path)`) en lugar del nombre de la rama a `remove-worktree.sh`.
  - Soporte en `remove-worktree.sh` para detectar carpetas existentes directamente y fallback mediante `git worktree list --porcelain` si el nombre de carpeta difiere de la rama.
  - Omisión de prompts interactivos en `DROP DATABASE` al ejecutarse con `--force`.

---

## [1.6.0] - 2026-11-03

### ✨ Nuevas Funcionalidades (Features)
- **Aprovisionamiento de Worktrees Multiproyecto desde MCP**:
  - Nueva herramienta MCP `list_workspaces` para descubrir dinámicamente los proyectos registrados en Orbit (`data/workspaces.json`) con sus ramas base, tecnologías y rutas.
  - Actualización de `create_workspace_bubble` permitiendo aprovisionar tareas en cualquier proyecto sin restricciones de enum.
- **Asignación Atómica de Prioridades (`P0`-`P3`)**:
  - Parámetro de prioridad expuesto en la herramienta MCP y procesado en `CreateBubbleRequest`.
  - Integración inmediata con `bubbles_metadata.json`, destacando la tarea en la cima del dashboard web de Orbit con su badge rojo `P0 (Máxima)`.
- **Generación Automática de `TASK.md` y Exclusión de Git**:
  - Creación automática del briefing de tarea en la raíz del nuevo worktree con detalles de objetivos, contexto y criterios de aceptación en checkboxes.
  - Exclusión automática en `.git/info/exclude` tanto en el worktree como en el repositorio principal, garantizando que el archivo nunca se marque como untracked ni se commitee por error a los remotos.
- **Apertura Inteligente de Sesión ConPTY**:
  - Parámetros `spawn_session` y `session_role` (`claude` o `shell`), permitiendo iniciar directamente Claude Code interactivo o una PowerShell limpia vinculada a la burbuja en Orbit.

---

## [1.5.2] - 2026-10-26

### 🐛 Correcciones y Mejoras (Bug Fixes & Enhancements)
- **Restauración de Selección de Texto y Copiado con Ratón en Terminal**:
  - Corrección en `terminal.js` evitando que el protocolo de captura de ratón (Mouse Tracking activado por ConPTY o Claude Code) deshabilite el servicio de selección de texto de xterm.js.
  - Arrastre normal de ratón ahora siempre selecciona texto; se requiere `Alt` únicamente si se desea pasar eventos de clic a aplicaciones TUI.
  - Copiado inteligente con clic derecho: copia el texto seleccionado al portapapeles y limpia la selección; si no hay texto seleccionado, pega el contenido del portapapeles (comportamiento idéntico a Windows Terminal y PuTTY).
  - Resaltado visual acentuado de selección (`rgba(56, 189, 248, 0.35)`) para clara visibilidad del texto marcado.
- **Resiliencia y Auto-Reconexión de Terminales Web**:
  - Implementación de reconexión automática en los sockets WebSocket de terminal (`termWs` y `termWs2`) tras desconexiones inesperadas o reinicios del demonio Orbit.
  - Detección de sockets cerrados en el ciclo de polling (`fetchSessions`), reanudando terminales activas sin necesidad de recargar la página.
- **Optimización de Latencia INP (Interaction to Next Paint)**:
  - Actualización visual inmediata de clases activas en `selectBubble` cediendo un micro-frame (`requestAnimationFrame`) antes de inicializar la terminal, reduciendo la latencia de respuesta de 776ms a menos de 20ms.

---

## [1.5.1] - 2026-10-22

### ⚡ Optimización y Rendimiento (Performance)
- **Eliminación del Bucle de Reflow en Terminal (`ResizeObserver`)**:
  - Corrección del bucle infinito de recálculo de layout en `terminal.js` incorporando detección y memorización de dimensiones con tolerancia de micro-jitter (< 2px) en `initTerminalResizeObserver()`.
  - Asignación condicional de desplazamiento de scroll (`scrollLeft = 0`) para evitar ensuciar y forzar la reevaluación síncrona del layout (*forced synchronous reflow*) antes de llamar a `fitAddon.fit()`.
- **Prevención de Destrucción Masiva del DOM en Polling (`fetchSessions`)**:
  - Implementación de un mecanismo de huella digital (*snapshot fingerprint*) en `fetchSessions()`, eliminando la reescritura innecesaria de `#bubbles-container` y subtabs de terminales cada 3.5 segundos cuando no hay cambios de estado.
  - Pausa inteligente del ciclo de polling cuando la pestaña se encuentra oculta o en segundo plano (`document.hidden`), con sincronización inmediata al recuperar el foco (`visibilitychange`).
- **Control de Versiones de Recursos Estáticos (Cache Busting)**:
  - Sufijo de control de versiones actualizado a `?v=2.3.1` en `index.html` (incluyendo `calendar.js`) para garantizar que los navegadores invaliden la caché previa y carguen los scripts optimizados.

---

## [1.5.0] - 2026-10-22

### 🚀 Añadido (Added)
- **Asignación Inteligente de Handoffs en Madrugada**:
  - Lógica automática para registrar handoffs realizados entre las `00:00:00` y las `04:59:59` (12:00 AM a 5:00 AM) en el calendario del **día hábil anterior**.
  - Días hábiles laborales de Martes a Viernes retroceden al día inmediatamente anterior (Lunes a Jueves).
  - Handoffs de madrugada en Sábado, Domingo o Lunes retroceden y se consolidan en el **Viernes hábil anterior**, evitando registrar jornadas en fines de semana.
  - Horario diurno regular (`>= 05:00:00`) mantiene la fecha del día actual.
- **Control de Fecha y Visibilidad en el Web Cockpit**:
  - Selector de fecha incorporado en el modal de Handoff (`#modal-handoff`) permitiendo confirmar o modificar el día de registro con retroalimentación visual (`🌙 Madrugada: asignado al día hábil anterior`).
  - Aviso contextual dinámico en el modal de Finalizar Jornada (`#modal-end-of-day`) indicando el día de registro objetivo para auto-guardados masivos.
  - Inicialización del calendario diario enfocando la jornada hábil efectiva al ingresar en horas de la madrugada.
- **Mejoras en el Protocolo MCP y CLI de Agentes**:
  - Herramienta MCP `save_daily_handoff` actualizada con parámetro opcional `date` y directrices para agentes Claude Code y Antigravity.
  - Auto-detección del día hábil anterior en `update_daily_handoff` y `delete_daily_handoff` al omitirse la fecha en horas de madrugada.
  - Script CLI `remotepc-handoff.py` actualizado con soporte de fecha hábil.

---

## [1.4.0] - 2026-10-21

### 🚀 Añadido (Added)
- **Arquitectura de Plugins y Extensiones (Estilo Pear Desktop)**:
  - Sistema modular y dinámico de plugins gestionado desde el Web Cockpit y persistido en `data/plugins.json`.
  - Panel visual de plugins con interruptores ON/OFF inmediatos, tarjetas de información, metadatos y formulario de configuración expandible con soporte para credenciales enmascaradas.
  - Notificación de reinicio con un solo clic (`Restart Required`) que reinicia el demonio Orbit restaurando de forma transparente todas las terminales y pseudoterminales PTY activas.
- **Plugin de Transcripción Groq Whisper LPU (`groq_whisper`)**:
  - Extracción y compresión de audio mediante FFmpeg a formato MP3 mono de 16 kHz (48 kbps) optimizado para speech-to-text.
  - Integración nativa con la API de Groq Whisper (`whisper-large-v3-turbo` y `whisper-large-v3`) con velocidad de inferencia ultra-rápida.
  - Soporte inteligente para archivos de audio de gran tamaño (> 24 MB) mediante segmentación automática en fragmentos temporales y ensamblado secuencial con marcas de tiempo relativas.
  - Herramientas MCP dinámicas (`transcribe_video` y `extract_audio`) expuestas automáticamente a Claude Code, Antigravity y asistentes compatibles solo cuando el plugin está habilitado.
- **Transcriptor Web Interactivo (Web Cockpit)**:
  - Modal accesible desde la cabecera, la paleta de comandos (`Ctrl+K`) y el menú de acciones contextuales.
  - Soporte para arrastrar y soltar (Drag & Drop) archivos multimedia (`.mp4`, `.mkv`, `.mov`, `.webm`, `.mp3`, `.wav`) o especificar rutas locales absolutas en Windows.
  - Selector de idioma, marcas de tiempo opcionales `[MM:SS]`, copia al portapapeles, descarga en `.txt` y anexo directo a las Notas Diarias de Hoy en el calendario.
- **Flujo de Trabajo CI y Plantillas de GitHub**:
  - Nuevo workflow de validación automática de Pull Requests (`validate-pr.yml`).
  - Plantillas interactivas en formato YAML para reporte de bugs, solicitudes de características y tareas de refactorización.
  - Reglas y directrices de seguridad para agentes de IA (`AGENTS.md`).

### 🐛 Corregido (Fixed)
- **Desplazamiento Horizontal y Desbordamiento en Terminal ConPTY**:
  - Activación de `windowsMode: true` en todas las instancias de xterm.js (`termObj`, `termObj2`, `quakeTermObj`) para delegar el control de salto y buffer al ConPTY nativo de Windows, eliminando el desplazamiento cíclico de texto hacia la izquierda.
  - Reubicación de márgenes/paddings a contenedores envolventes (`.term-pane`), garantizando que `FitAddon` mida con precisión matemática de píxel las columnas reales del pseudoterminal.
  - Bloqueo estricto de desplazamiento horizontal con `overflow-x: hidden !important` y reseteo forzado de `scrollLeft = 0` en eventos de redimensionamiento y limpieza (`Ctrl+L`).
  - Sincronización automática de dimensiones PTY mediante `ResizeObserver` reactivo al colapsar/expandir la barra lateral o redimensionar paneles divididos.

---

## [1.3.1] - 2026-10-15

### 🐛 Corregido (Fixed)
- **Renderizado de Notas de la Versión (Patch Notes)**:
  - Integración completa con el parser `marked.js` en el modal de actualización del Web Cockpit (`#modal-update`), renderizando el Markdown de GitHub Releases en HTML estructurado.
  - Nueva clase tipográfica `.update-changelog-body` en `modals.css` con diseño dedicado para títulos, listas con viñetas legibles, badges de código (`<code>`) en cian y contenedor responsivo ampliado con scroll suave.
  - Corrección de secuencias de escape y comillas invertidas en las notas publicadas en GitHub Releases.

---

## [1.3.0] - 2026-10-15

### 🚀 Añadido (Added)
- **Herramientas MCP para Servidores de Desarrollo (`orbit mcp`)**:
  - Nuevas herramientas nativas para Claude Code y asistentes de IA:
    - `start_project_server`: Inicia el servidor de desarrollo del workspace vinculándolo a una sesión PTY interactiva (`devserver-<id>`).
    - `get_project_server_status`: Inspección en tiempo real de estado, PID, puerto y últimas líneas de salida.
    - `stop_project_server`: Detención ordenada del servidor y liberación del puerto.
  - Sincronización transparente: los logs de arranque y compilación se visualizan en vivo tanto en el Web Cockpit como en la App Móvil.
- **Rediseño Integral de Orbit Mobile (4 Pestañas)**:
  - Nueva interfaz moderna con Jetpack Compose y navegación por pestañas:
    - 🪐 **Cockpit**: Gestión de workspaces, burbujas/tareas activas y diálogo de creación rápida.
    - ⚡ **Servers**: Switch on/off para servidores de desarrollo, visualización de puertos y logs.
    - 📋 **Daily Standup**: Generación automática de resumen de tareas y avance diario.
    - 📊 **Monitor**: Telemetría del host (CPU, memoria, disco, IP de red/Tailscale y versión de Orbit).
- **Integración Avanzada de Repositorios Git y Workspaces**:
  - Detección y vinculación de repositorios Git en workspaces.
  - Creación de tareas clonando ramas existentes con buscador predictivo en tiempo real (probado sobre más de 1,200 ramas).
  - Selector segmentado interactivo (Nueva Rama / Rama Existente) con caché inteligente y botón de refresco forzado.
  - Soporte para inicialización de bases de datos mediante dumps SQL personalizados (`.sql`/`.dump`).

### 🐛 Corregido (Fixed)
- **Compatibilidad con Ramas Jerárquicas (`feature/TAR-xxx`)**:
  - Soporte completo para ramas con barras en el nombre durante la creación de worktrees.
  - Emparejamiento resiliente de bubbles en el backend incluso si el directorio o schema ya existían localmente.
- **Ajuste Visual y Anti-Wrap en Tarjetas de Tareas**:
  - Rediseño en 2 filas del encabezado de las tarjetas en la barra lateral del Web Cockpit.
  - Prevención de desbordamiento y saltos de línea en badges de estado (`nowrap`), eliminando estiramientos verticales.

---

## [1.2.1] - 2026-10-13

### 🐛 Corregido (Fixed)
- **Desincronización de Terminal ConPTY**:
  - Deduplicación y debounce en eventos de resize (`fitActiveTerminal` y `fitSplitTerminal`) para prevenir spam de `ResizePseudoConsole` a Windows ConPTY y evitar sobreescritura de caracteres en TUIs interactivas como Claude Code.
  - Sincronización precisa de 250ms tras animaciones de la barra lateral.
- **Repintado de Pantalla (`Ctrl+L`)**:
  - La acción de limpiar buffer (`clearActiveTerminal`) ahora envía Form Feed (`\x0c` / `Ctrl+L`) al PTY para forzar el repintado íntegro de la aplicación interactiva activa.
  - Añadido botón de acceso rápido `Ctrl+L` en la barra inferior del terminal.
- **Ocultamiento de Barra Lateral**:
  - Corrección de visibilidad estricta (`visibility: hidden !important`) en `.sidebar.collapsed` evitando filtrado de botones en el borde de la pantalla.

---

## [1.2.0] - 2026-10-12

### 🚀 Añadido (Added)
- **Abstracción Universal de Workspaces**:
  - Soporte multi-proyecto para cualquier repositorio Git del usuario persistido en `data/workspaces.json`.
  - Gestor visual de proyectos en el Cockpit con explorador de carpetas locales del host y pestañas dinámicas.
  - Aislamiento automático de Git worktrees (`.worktrees/<taskId>`) y configuración de dev servers por proyecto.
  - Endpoints CRUD (`/api/workspaces`) y verificación integral de workspaces en `orbit doctor`.
- **Pipeline de Migración Automática (`orbit migrate`)**:
  - Migración desatendida y sin pérdida de datos para instalaciones existentes y upgrades directos.
  - Auto-descubrimiento y consolidación de proyectos previos (Aditum, Brif, etc.), handoffs y notas diarias en `%LOCALAPPDATA%\Orbit`.
  - Gancho de migración automático al iniciar el servidor y paso integrado en `Orbit-Setup.exe`.
- **Rediseño Limpio del Web Cockpit Header**:
  - Reorganización de la barra superior en 3 bloques despejados: Telemetría (RAM + VPN), Herramientas Rápidas (`Ctrl+K`, `Quake`, `Cierre de Día`) y Menú Unificado `⚙️ Sistema`.
  - Menú desplegable centralizado con accesos a QR Pairing, Seguridad/PIN, copia rápida de Token y URL LAN, alternador de alertas sonoras, diagnóstico Doctor y recarga.

---

## [1.1.0] - 2026-10-12

### 🚀 Añadido (Added)
- **Auto-Actualizador Integrado (`orbit update` & Web Cockpit)**:
  - Detección automática y periódica de nuevas versiones desde GitHub Releases cada 15 minutos en el Web Cockpit.
  - Modal interactivo de actualización con visualización del changelog oficial y botón para aplicar en caliente.
  - Reemplazo seguro in-place del ejecutable en ejecución (`ApplyUpdate`) con rotación `.old` en Windows y limpieza en el siguiente arranque.
  - Subcomandos de consola: `orbit check-update` y `orbit update`.
- **Orbit Doctor - Diagnósticos del Sistema (`orbit doctor`)**:
  - Suite de diagnóstico integral de conectividad (LAN, Tailscale, ZeroTier, VPN).
  - Verificación de puertos y listeners locales, detección de reglas del Firewall de Windows.
  - Chequeo de salud del gestor de terminales PTY, shell predeterminado y persistencia de datos.
  - Salida formateada con colores en consola y endpoint API (`GET /api/system/doctor`).
- **Servicio en Segundo Plano & Autoarranque (Daemon)**:
  - Subcomandos completos: `orbit service install`, `orbit service start`, `orbit service stop`, `orbit service status`, `orbit service uninstall`.
  - Soporte multiplataforma: Windows Startup Registry / Scheduled Tasks, macOS Launchd (`LaunchAgents`) y Linux Systemd user services.
  - Control de servicio y estado en tiempo real desde el Web Cockpit y Command Palette (`Ctrl+K`).
- **Emparejamiento Rápido por Código QR (QR Pairing)**:
  - Generación de código QR dinámico en el Cockpit para conectar instantáneamente la app móvil Orbit Mobile sin tipear IPs ni tokens manualmente.
  - Sincronización automática del QR en pantalla ante rotaciones de token o cambios de red.
- **Hardening de Seguridad, Control de Tokens & PIN Maestro**:
  - Rotación dinámica de tokens en caliente (`orbit token rotate`, `POST /api/system/token/rotate`) con invalidación inmediata del token previo y sincronización thread-safe (`sync.RWMutex`).
  - Configuración de PIN maestro de seguridad (`orbit pin set/status/remove`, `POST /api/system/pin/set`) necesario para consultar o rotar el token.
  - Bloqueo de pantalla interactivo del Web Cockpit (`Alt + L` / `cockpit-lock-overlay`) con efecto glassmorphism, desbloqueable mediante PIN o token.
- **Migración Automática & Robustez de Almacenamiento**:
  - Lógica inteligente de resolución de carpetas (`config.GetDataDir()`): priorización estricta de carpetas con datos reales sobre directorios vacíos.
  - Migración automática y transparente de handoffs, notas y configuración al instalar `Orbit-Setup.exe` en `%LOCALAPPDATA%\Orbit`.
  - Script oficial de desinstalación limpia para Unix (`scripts/uninstall.sh`) empaquetado en todas las releases de Linux y macOS.
- **Rebranding Oficial a Orbit & Assets de Marca**:
  - Rebranding completo del ecosistema a **Orbit** con alias retrocompatible `remotepc-server`.
  - Logotipo oficial vectorial SVG, favicon y assets de marca integrados en el Cockpit, instalador (`orbit.ico`) y app móvil.

### 🐛 Corregido (Fixed)
- **Aislamiento de Almacenamiento en Subdirectorios**: Corrección del escenario donde ejecutar el binario desde subcarpetas (`server/`) creaba una carpeta `data` huérfana vacía que ocultaba los handoffs y notas del usuario.
- **Fallbacks en Calendario y Metadatos**: Búsqueda recursiva de respaldo para notas Markdown y `bubbles_metadata.json` ante cambios de directorio de ejecución.

---

## [1.0.0] - 2026-10-11

### Añadido (Added)
- **Servidor MCP Nativo en Go (`remotepc-server mcp`)**:
  - Implementación completa del protocolo Model Context Protocol (JSON-RPC 2.0 sobre stdio) sin dependencia de Python.
  - 10 herramientas para agentes de IA: `save_daily_handoff`, `get_standup_pending`, `get_today_note`, `update_daily_handoff`, `delete_daily_handoff`, `add_daily_todo`, `append_daily_note`, `list_workspace_bubbles`, `get_bubble_context`, `create_workspace_bubble`.
  - Auto-arranque silencioso del daemon en segundo plano si Claude invoca una herramienta cuando el servidor está inactivo.
- **Subcomandos de Autoservicio CLI**:
  - `setup-mcp`: Configuración desatendida para Claude Code CLI (`~/.claude.json`) y Claude Desktop (`%APPDATA%\Claude`).
  - `uninstall-mcp`: Eliminación limpia de las configuraciones MCP.
  - `add-path` y `remove-path`: Manipulación directa del `PATH` del usuario en el registro de Windows con notificación broadcast (`WM_SETTINGCHANGE`).
  - `install` y `uninstall`: Procedimientos de auto-instalación completa en un comando.
- **Instalador Gráfico (`RemotePC-Setup.exe`)**:
  - Empaquetador Inno Setup 6 con compresión LZMA2 (~4.7 MB).
  - Instalación por usuario en `%LOCALAPPDATA%\RemotePC` sin requerir permisos de Administrador ni elevación UAC.
  - Asistente multilenguaje (Español / Inglés) con tareas seleccionables para `PATH`, `MCP` y acceso directo.
- **Herramientas de Build y Limpieza**:
  - `scripts/build-installer.ps1`: Automatización de compilación y empaquetado del instalador.
  - `scripts/clean.ps1`: Purgado de binarios, logs y reseteo de buffers de sesiones.
- **Windows Pseudo Console (ConPTY) Nativo**:
  - Emulación completa de terminal interactivo para Claude Code (colores 24-bit ANSI, spinners, cursores).
  - Persistencia de sesiones en segundo plano tipo tmux con buffer circular de 2 MB.
- **Eco Workspace Hub**:
  - Gestión de tareas y bubbles para múltiples espacios (Aditum y Brif).
  - Soporte para Git Worktrees y clones ultraligeros de bases de datos MySQL multi-esquema.
- **Integración con Windscribe VPN**:
  - Conexión, desconexión y cambio en caliente de servidores y protocolos vía CLI sin bloqueos de proceso.
  - Priorización de interfaces físicas para garantizar conectividad LAN con el móvil.
- **Cliente Android Nativo**:
  - Interfaz en Jetpack Compose con scroll cinético sub-píxel.
  - Barra de atajos rápidos para Claude Code (`ESC`, `TAB`, `Ctrl+C`, `Yes/No`, comandos slash).
  - Explorador remoto de directorios de la PC.

### Modificado (Changed)
- **Aislamiento de Datos de Runtime**: Migración de todos los archivos generados en tiempo de ejecución (`calendar_notes`, `bubbles_metadata.json`, `sessions_state.json`) a una carpeta centralizada `data/` totalmente ignorada por git.
- **Arquitectura Monorepo Limpia**: Estructuración en `server/`, `android/`, `installer/`, `scripts/` y `data/`.
