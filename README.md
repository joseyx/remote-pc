<div align="center">

<img src="assets/orbit-logo.png" alt="Orbit Logo" width="124" height="124" style="border-radius: 28px;" />

# 🚀 Orbit

### The Local-First Developer Cockpit & Native AI MCP Orchestrator

[![CI - Test & Build](https://github.com/joseyx/remote-pc/actions/workflows/ci.yml/badge.svg)](https://github.com/joseyx/remote-pc/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.23+-00ADD8?style=flat&logo=go)](https://golang.org)
[![Android](https://img.shields.io/badge/Android-Kotlin%20%2B%20Compose-3DDC84?style=flat&logo=android)](https://developer.android.com)
[![Protocol](https://img.shields.io/badge/AI%20Protocol-MCP%20JSON--RPC%202.0-8A2BE2?style=flat)](https://modelcontextprotocol.io/)
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6?style=flat)](https://github.com/joseyx/remote-pc)
[![Installer](https://img.shields.io/badge/Installer-Inno%20Setup%20%2B%20Unix%20Script-orange?style=flat)](dist/Orbit-Setup.exe)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

<p align="center">
  <b>Controla Claude Code, terminales interactivas (ConPTY / POSIX PTY) y flujos multi-proyecto desde tu teléfono Android o navegador web.</b><br>
  Integración nativa con <b>Model Context Protocol (MCP)</b>, Git Worktrees aislados, bóvedas de Obsidian, bases de datos multi-esquema y Windscribe VPN.
</p>

[Instalación Rápida](#-instalación-rápida) •
[Integración MCP](#-servidor-mcp-nativo-para-agentes-ia) •
[Características](#-características-principales) •
[Arquitectura](#-arquitectura-del-sistema) •
[Comandos CLI](#-comandos-cli-de-orbit) •
[App Android](#-aplicación-móvil-android) •
[API REST & WS](#-referencia-de-la-api-rest-y-websockets)

---

</div>

## 💡 ¿Qué es Orbit?

**Orbit** es una suite completa de desarrollo y orquestación diseñada para eliminar la fricción al trabajar con herramientas de inteligencia artificial (**Claude Code**, Antigravity) y proyectos de software complejos con múltiples ramas y worktrees.

A diferencia de clientes SSH genéricos que rompen cursores y secuencias ANSI, Orbit emula consolas interactivas mediante **Windows Pseudo Console (ConPTY)** en Windows y **POSIX pseudo-terminals (`creack/pty`)** en macOS y Linux, persistiendo sesiones en segundo plano al estilo tmux con búfer circular de 2 MB y permitiendo la interacción bidireccional desde **Android**, **Web (Orbit Cockpit)** y **Agentes de IA**.

> [!TIP]
> **100% Autónomo y Privado:** Sin servidores en la nube de terceros, sin telemetría y con latencia ultrabaja en red local (Wi-Fi) o redes privadas virtuales (Tailscale).

---

## ⚡ Instalación Rápida

### Opción 1: Windows (Instalador Gráfico Asistido)
1. Descarga el instalador compilado [`dist/Orbit-Setup.exe`](dist/Orbit-Setup.exe) (**4.7 MB**).
2. Ejecuta el asistente de instalación:
   - Se instala por usuario en `%LOCALAPPDATA%\Orbit` (no requiere permisos de Administrador).
   - `[x]` Agrega automáticamente `orbit` y alias `remotepc-server` al `PATH` del usuario.
   - `[x]` Configura el servidor MCP en **Claude Code** y **Claude Desktop** de forma desatendida.
3. ¡Listo! Abre cualquier terminal y ejecuta `orbit` para iniciar el Cockpit.

### Opción 2: macOS & Linux (Script Automatizado)
Instala y configura el binario y el servidor MCP en un solo comando:
```bash
./scripts/install.sh
```
O directamente con curl:
```bash
curl -fsSL https://raw.githubusercontent.com/joseyx/remote-pc/main/scripts/install.sh | bash
```

### Opción 3: Compilación desde Código Fuente (Multiplataforma)
```bash
# 1. Clonar el repositorio
git clone https://github.com/joseyx/remote-pc.git
cd "remote-pc"

# 2. Compilar el binario Go
cd server
go build -ldflags="-s -w" -o ../bin/orbit ./cmd/server
cd ..

# 3. Registrar MCP en Claude Code, Claude Desktop y Antigravity CLI
./bin/orbit setup-mcp

# 4. Iniciar Orbit Cockpit
./bin/orbit
```

---

## 🤖 Servidor MCP Nativo para Agentes IA

Orbit implementa el protocolo **Model Context Protocol (MCP)** directamente en Go por `stdio`, permitiendo a **Claude Code**, **Claude Desktop** y otros agentes interactuar con tu entorno de desarrollo sin necesidad de instalar Python ni librerías externas.

### Configuración en 1 Clic
```bash
orbit setup-mcp
```
Este comando detecta y configura automáticamente tus clientes:
- **Claude Code CLI**: Agregado a `~/.claude.json`.
- **Claude Desktop**: Configurado en `%APPDATA%\Claude` (Windows), `~/Library/Application Support/Claude` (macOS) o `~/.config/Claude` (Linux).
- **Antigravity CLI (`agy`)**: Agregado a `~/.gemini/config/mcp_config.json`, el único archivo MCP que lee agy. Conserva los demás servidores y guarda un respaldo antes del primer cambio.

Dentro de una terminal de Orbit, el servidor MCP le pide al agente que informe su estado con `report_status` en cada tarea de varios pasos, para que la tarjeta de su bubble muestre en qué va.

Verifica el estado en cualquier momento con:
```bash
claude mcp list
# orbit: C:\...\orbit.exe mcp - √ Connected
```

### Catálogo de Herramientas MCP (29 Herramientas Base)

Las herramientas de plugins (ClickUp, Groq Whisper) se suman mientras el plugin está activo.

| Herramienta | Descripción |
| :--- | :--- |
| `save_daily_handoff` | Registra el cierre de tarea y avances de la jornada en el Calendario con Git snapshot automático. |
| `get_standup_pending` | Consulta los pendientes dejados en el último handoff o fecha previa para standups diarios. |
| `get_today_note` | Lee la nota diaria y los handoffs registrados en el Calendario para hoy. |
| `update_daily_handoff` | Actualiza o modifica un handoff existente de la jornada. |
| `delete_daily_handoff` | Elimina un handoff registrado. |
| `add_daily_todo` | Agrega micro-tareas accionables con checkboxes `[ ]` o `[x]` a la bitácora del día. |
| `append_daily_note` | Anexa notas libres, comandos o apuntes en Markdown a la nota diaria. |
| `list_workspace_bubbles` | Lista todos los workspace bubbles, ramas Git, puertos dev y esquemas de BD. |
| `get_bubble_context` | Obtiene el estado Git detallado (rama, commits ahead/behind, archivos modificados) de la tarea actual. |
| `create_workspace_bubble` | Crea un nuevo worktree y branch aislado para una tarea (soporta Aditum y Brif). |
| `list_workspaces` | Lista los workspaces (repositorios) registrados con su ruta y rama base. |
| `update_workspace_bubble` | Cambia el estado de ciclo de vida o la prioridad de una bubble. |
| `start_project_server` | Inicia el servidor de desarrollo del workspace o bubble en una terminal de Orbit. |
| `get_project_server_status` | Indica si el servidor de desarrollo está corriendo, con su puerto y logs recientes. |
| `stop_project_server` | Detiene el servidor de desarrollo. |
| `list_projects` | Lista los proyectos con su progreso y cuántas tareas están listas para empezar. |
| `get_project` | Muestra un proyecto: progreso por fase, «Listas para empezar», bloqueadas o en espera, y tabla de tareas con su bubble. |
| `save_project` | Crea un proyecto o reemplaza su definición desde un JSON (importación inicial o reimportación). |
| `sync_project_tasks` | Aplica los estados que el agente leyó del tracker externo (`pending`, `in_progress`, `review`, `done`, `blocked`). |
| `update_project_task` | Cambia una tarea: estado, dependencias, notas locales o una espera con motivo y fecha. |
| `start_project_task` | Crea la bubble de una tarea con el prefijo de rama y la rama base de su fase. |
| `get_bubble_task` | Muestra la ficha de la tarea de una bubble (su `TASK.md`): descripción, criterios con su avance, notas y último handoff. |
| `update_bubble_task` | Actualiza la descripción, los criterios de aceptación o las notas de trabajo de la ficha, sin tocar el resto del archivo. |
| `list_notes` | Lista las notas personales (pestaña «💡 Notas»), con búsqueda y filtro por etiqueta. |
| `get_note` | Muestra una nota personal completa por su ID o su título. |
| `save_note` | Crea una nota personal (no duplica títulos) o reemplaza una existente con `note_id`. |
| `append_note` | Agrega texto al final de una nota sin tocar lo que ya tiene; si no existe una con ese título, la crea. |
| `report_status` | El agente informa en qué va (`working`, `blocked` o `done`) con una línea de resumen, que se ve en la tarjeta de su bubble. |
| `list_attention` | Lista lo que espera por ti, lo más urgente primero: permisos y preguntas de los agentes (con el diálogo y sus opciones tal como se ven en su terminal), agentes que terminaron o se trabaron, y menciones de ClickUp sin responder. |

---

## 🗂️ Proyectos: fases, dependencias y tareas listas para empezar

Un **proyecto** agrupa el trabajo de un workspace: `Workspace → Proyecto → Fases → Tareas → bubble`. El tracker del equipo (Notion, Jira, Linear…) sigue siendo la fuente de verdad de los estados; Orbit agrega lo que el tracker no resuelve bien: dependencias entre tareas, esperas, qué tarea está lista para empezar y el enlace con la bubble donde se trabaja.

- **Fases** con orden, criterios de salida y la convención de ramas de sus tareas: `branchPrefix` (`hotfix`, `feature` o vacío = la del workspace) y `baseBranch` (vacío = la del workspace). Una fase `hotfix` debe indicar su `baseBranch` (la rama de producción): la base por defecto del workspace es la de desarrollo.
- **Tareas** con clave única (`F0-01`), ID del ticket (`PRJ-101`, se usa en el nombre de la rama), estado normalizado (`pending`, `in_progress`, `review`, `done`, `blocked`) más la etiqueta original del tracker, dependencias (por clave o por ticket, sin ciclos), prioridad, enlace, notas locales y una **espera** opcional (motivo y fecha «hasta»).
- Una tarea está **lista** cuando está pendiente, todas sus dependencias existen en el proyecto y están hechas, no tiene una espera activa y todavía no tiene bubble. Las tareas `external` representan dependencias fuera del proyecto: no tienen fase ni cuentan en el progreso.
- Cada tarea se enlaza sola con su bubble cuando el ID del ticket aparece como palabra completa en la rama o el nombre de la bubble (`PRJ-101` coincide con `hotfix/PRJ-101` y `hotfix/PRJ-101-PRJ-205`, no con `PRJ-1010`). Una tarea sin ticket se enlaza solo con la rama que termina exactamente en su clave (`hotfix/F0-01`), y su clave debe tener al menos 3 caracteres.
- **▶ Crear bubble** (o `start_project_task`) crea el worktree con la rama de la fase: `hotfix/PRJ-101` o `feature/PRJ-101` (en Brif, `fix/` y `feat/`), desde la rama base de la fase, con un `TASK.md` con el título, resumen y enlace del ticket.
- En el Cockpit, el botón **🗂️ Proyectos** del encabezado muestra cuántas tareas están listas y abre un panel con el progreso por fase, «Listas para empezar», las externas, y edición rápida del estado y de las esperas. (La gestión de repositorios pasó a llamarse **⚙️ Workspaces**.)
- En la barra lateral, cada bubble de una tarea de proyecto lleva un chip con el color, el nombre corto y la fase del proyecto (clic: abre el panel en esa tarea), y el orden **Proyecto** agrupa las bubbles en secciones plegables por proyecto más «Sin proyecto». Cada proyecto puede tener `shortName` y `color` (`#rrggbb`); sin color se usa uno estable derivado de su `id`.
- Los datos viven en `data/projects.json`; la API es `/api/projects` (el listado incluye `bubbleLinks`: qué bubble pertenece a qué tarea) y cada cambio se avisa en vivo por `/ws/events` (`projects`).

### Flujo con un agente como puente

Orbit no se conecta al tracker. Un agente (Claude Code, por ejemplo) lee el tracker con su propio conector y le pasa a Orbit los datos normalizados por MCP:

1. **Importar una vez** con `save_project`:

   ```json
   {
     "id": "demo",
     "workspace": "demo",
     "name": "Demo",
     "shortName": "Demo",
     "color": "#a855f7",
     "phases": [
       { "id": "F0", "name": "Fase 0", "branchPrefix": "hotfix", "baseBranch": "main", "exitCriteria": ["Todo desplegado"] },
       { "id": "F1", "name": "Fase 1", "branchPrefix": "feature" }
     ],
     "tasks": [
       { "key": "F0-01", "externalId": "PRJ-101", "title": "Preparar la base", "phaseId": "F0" },
       { "key": "F0-02", "externalId": "PRJ-102", "title": "Migrar datos", "phaseId": "F0", "dependsOn": ["F0-01", "EXT-1"] },
       { "key": "EXT-1", "title": "Acceso de otro equipo", "external": true }
     ]
   }
   ```

2. **Sincronizar** cuando haga falta con `sync_project_tasks`: el agente traduce cada estado del tracker (por ejemplo «En QA» → `review`) y manda la etiqueta original en `external_status`.
3. **Elegir y arrancar**: `get_project` muestra las tareas listas; `start_project_task` (o el botón del panel) crea su bubble.

Reimportar con `save_project` no pisa lo local: las tareas que ya existían conservan su espera y sus notas si el JSON no las trae, y su estado si se omite `status`; el proyecto conserva su `color` y su `shortName` si no vienen.

---

## 📋 Ficha de la tarea

La pestaña **📋 Tarea** de cada bubble muestra su `TASK.md`: el archivo que Orbit crea en la raíz del worktree (excluido de Git) y que también lee el agente que trabaja en la bubble. Sirve para no perder el hilo de qué se hace en cada una.

- **Contenido:** la descripción y los criterios de aceptación como casillas que se marcan con un clic, más **✏️ Editar** para cambiar el archivo completo.
- **Al costado:** enlaces (el ticket, la tarea del proyecto y las PRs de la bubble), el avance de las casillas, el **último handoff** de la bubble (lo que quedó pendiente) y las **notas de trabajo**, que se editan ahí.
- **Secciones:** Orbit reconoce `## Descripción` (u `## Objetivo`), `## Criterios de aceptación` (o `## Requerimientos`) y `## Notas de trabajo`; el resto del archivo es Markdown libre.
- **Sin pisar cambios:** cada guardado manda la versión que se leyó; si el archivo cambió entretanto (lo editó el agente u otra ventana), Orbit no escribe y muestra la versión nueva.
- **Desde el tracker:** Orbit no se conecta al tracker. Un agente lee el ticket con su conector y lo escribe con `update_bubble_task` (`description`, `criteria`, `notes`); al reimportar los criterios, los que ya estaban marcados siguen marcados.
- **API:** `GET/PUT /api/bubbles/{id}/task`, `PATCH /api/bubbles/{id}/task/sections/{description|criteria|notes}` y `POST /api/bubbles/{id}/task/checkboxes/{n}`, con el aviso `taskdoc` en `/ws/events`.

---

## 💡 Notas personales

La pestaña **💡 Notas** (y el botón de la cabecera, que la abre aunque no haya una bubble abierta) guarda tips, comandos y lecciones que conviene recordar entre proyectos.

- **Archivos:** cada nota es un `.md` en `data/notes/`, con `title`, `tags`, `created` y `updated` en el front matter. Un `.md` escrito a mano también se lista (el título sale del primer `# ` o del nombre del archivo).
- **Desde los agentes:** `save_note` crea una nota y `append_note` le suma un tip sin tocar el resto; pídeles, por ejemplo, «guarda este tip en mis notas de Orbit».
- **Búsqueda:** por palabras (sin distinguir mayúsculas ni tildes) y por etiqueta.
- **Sin pisar cambios:** si un agente agrega algo mientras editas, el editor lo avisa y al guardar eliges qué versión queda.
- **Borrar:** mueve el archivo a `data/notes/.papelera/`.
- **API:** `GET/POST /api/notes`, `GET/PUT/DELETE /api/notes/{id}` y `POST /api/notes/{id}/append`, con el aviso `notes` en `/ws/events`.

---

## ✨ Características Principales

```
                  ┌──────────────────────────────────────────┐
                  │              ORBIT COCKPIT               │
                  │   (Terminales, Bubbles, MCP, Obsidian)   │
                  └────────────────────┬─────────────────────┘
                                       │
         ┌─────────────────────────────┼─────────────────────────────┐
         ▼                             ▼                             ▼
┌──────────────────┐          ┌──────────────────┐          ┌──────────────────┐
│   Dual PTY Host  │          │   Agentic Hub    │          │  Workspace Hub   │
│ ConPTY & POSIX   │          │  MCP JSON-RPC    │          │ Git Worktrees    │
│ Buffer 2MB Tmux  │          │ Auto-Handoffs    │          │ Puertos & DBs    │
└──────────────────┘          └──────────────────┘          └──────────────────┘
```

1. **Terminales Persistentes Multiplataforma**: Sesiones de consola interactivas protegidas contra caídas de red y cierres accidentales. El búfer circular almacena los últimos 2 MB de historial.
2. **Workspace Bubbles & Git Worktrees**: Cambia de tarea sin contaminar tu directorio de trabajo. Crea ramas y carpetas de trabajo aisladas en segundos.
3. **Orbit Cockpit (Web Dashboard)**: Interfaz de usuario de alta densidad informativa inspirada en GitHub Dark, con paleta de comandos (`Ctrl+K`), terminal rápida Quake (`F12`), y monitor de recursos.
4. **Orbit Mobile (App Android Nativa)**: Cliente móvil en Kotlin + Jetpack Compose con atajos táctiles para Claude Code (`/compact`, `/pr`, `Ctrl+C`).
5. **Bridge con Obsidian**: Búsqueda e inspección instantánea de notas técnicas en tus bóvedas locales.
6. **Monitoreo de Sistema & VPN**: Estado en tiempo real de RAM, servicios de bases de datos locales (PostgreSQL, Docker) y túnel VPN Windscribe.

### 🔀 Plugin «PRs de GitHub»

Muestra en la tarjeta de cada bubble las PRs de su rama (`🔀 #78`, o `🔀 #40 · #41` si hay varias) y, opcionalmente, mueve su estado. Viene apagado: se activa en **Plugins → PRs de GitHub**.

- **Requisito:** [GitHub CLI](https://cli.github.com) instalado y con sesión (`gh auth login`). Orbit usa esa sesión y **no guarda ningún token**. Solo revisa workspaces cuyo `origin` está en github.com.
- **Qué consulta:** cada *N* minutos (10 por defecto, mínimo 5) hace **una consulta GraphQL por repositorio** con las ramas de todas sus bubbles, así que también encuentra PRs viejas de bubbles de larga vida. Omite `main`, `master`, `develop`, `development`, `production`, `release/*` y la rama base del workspace. Las PRs abiertas desde forks no cuentan.
- **Tarjeta:** el color indica el estado (abierta, borrador, aprobada, con cambios pedidos, mergeada, cerrada) y el tooltip muestra título, base y revisión. Clic en el número abre la PR en GitHub sin seleccionar la bubble. `Ctrl+K → Revisar PRs de GitHub` consulta en el momento.
- **Estado automático** (opción «Mover el estado de la bubble según sus PRs», activa por defecto; solo avanza):
  - con al menos una PR abierta, una bubble sin estado, *En curso*, *Pendiente*, *En cola* o *Pendiente de entrega* pasa a **🔀 PR abierta**;
  - una bubble en **🔀 PR abierta** (y solo ella) pasa a **✅ Finalizada** cuando no le queda ninguna PR abierta y al menos una está mergeada (un hotfix con PR a `production` y a `development` espera a ambas; las PRs cerradas sin mergear se ignoran);
  - una PR mergeada nunca finaliza una bubble *En curso*, *Pendiente*, *En cola*, *Pendiente de entrega* o sin estado: puede ser una PR vieja de una rama reutilizada o trabajo agregado después del merge;
  - una bubble *Finalizada* o con todas sus PRs cerradas sin mergear no se toca, y si cambias el estado a mano, Orbit lo respeta hasta que cambien sus PRs.
- **API y MCP:** `GET /api/github/prs`, `POST /api/github/prs/refresh` y el aviso `github` en `/ws/events`. Con el plugin activo, la tool MCP `get_bubble_prs` (con `refresh` opcional) y una línea de PRs en `get_bubble_context`.
- Si `gh` falta, no tiene sesión, no ve el repo o GitHub limita las consultas, el aviso queda en `lastError` (y una sola vez en el log), se conservan las PRs ya conocidas y, ante el límite de GitHub, Orbit espera 15 minutos antes de volver a intentar.

---

## 🏗️ Arquitectura del Sistema

```mermaid
graph TD
    subgraph Clientes["Clientes"]
        Mobile["App Android Kotlin/Compose"]
        Browser["Orbit Cockpit Web Dashboard"]
        ClaudeAgent["Claude Code / Claude Desktop"]
    end

    subgraph Daemon["Orbit Server Daemon (Go)"]
        API["Enrutador REST / API Server"]
        WSHub["Hub WebSockets / Multiplexor PTY"]
        MCPServer["Servidor MCP stdio JSON-RPC 2.0"]
        SessionMgr["Gestor de Sesiones & PTY Ring Buffer"]
        BubbleMgr["Gestor de Workspace Bubbles"]
        CalendarMgr["Calendario & Handoffs Registry"]
        ObsidianMgr["Obsidian Vault Discovery"]
    end

    subgraph SO["SO & Herramientas"]
        PTY["Motor PTY: ConPTY (Win) / creack/pty (Unix)"]
        GitCLI["Git CLI & Monorepo Worktrees"]
        ObsidianFS["Bóvedas Markdown de Obsidian"]
    end

    ClaudeAgent <-->|"stdio JSON-RPC"| MCPServer
    MCPServer <-->|"Internal API"| BubbleMgr
    MCPServer <-->|"Internal API"| CalendarMgr

    Mobile <-->|"HTTP / WebSockets"| API
    Browser <-->|"HTTP / WebSockets"| API
    API --> WSHub
    WSHub --> SessionMgr
    SessionMgr --> PTY
    BubbleMgr --> GitCLI
    ObsidianMgr --> ObsidianFS
```

---

## 💻 Comandos CLI de `orbit`

El ejecutable incluye herramientas completas de autoservicio para terminal:

```text
Uso:
  orbit [comando] [opciones]
  (alias retrocompatible: remotepc-server [comando] [opciones])

Comandos disponibles:
  (sin comando)      Inicia el servidor daemon y el Cockpit web
  mcp                Ejecuta el servidor MCP JSON-RPC 2.0 por stdio (para Claude)
  setup-mcp          Configura el servidor MCP en Claude Code y Claude Desktop
  uninstall-mcp      Remueve la configuración MCP de Claude Code y Claude Desktop
  add-path           Agrega el directorio del binario al PATH del usuario
  remove-path        Remueve el directorio del binario del PATH del usuario
  install            Instalación completa (PATH + MCP + Acceso directo)
  uninstall          Desinstalación limpia del entorno y MCP
  version            Muestra la versión de Orbit
  help               Muestra la ayuda de comandos

Opciones del servidor:
  -open              Abre el Cockpit web en el navegador al iniciar (defecto: true)
  -no-open           No abre el Cockpit web automáticamente
  -port <puerto>     Puerto HTTP a utilizar (defecto: 8080)
  -token <token>     Token de autenticación Bearer
  -host <ip>         Dirección IP para escuchar (defecto: 0.0.0.0)
```

---

## 📁 Estructura del Repositorio

```text
remote-pc/
├── assets/                     # Identidad visual, logos (PNG, SVG) e iconografía
├── android/                    # Cliente móvil Android Orbit Mobile (Kotlin + Compose)
│   ├── app/src/main/java/com/remotepc/app/
│   │   ├── data/               # Modelos de sesión, VPN y red (OkHttp/WebSocket)
│   │   ├── ui/                 # Interfaz Compose (Terminal, Atajos Claude, VPN Card)
│   │   └── AndroidManifest.xml
│   ├── build.gradle.kts
│   └── README.md
├── server/                     # Backend Go (Dual PTY host, Cockpit Web, Servidor MCP)
│   ├── cmd/server/             # main.go con router de CLI y servidor
│   ├── internal/
│   │   ├── api/                # Enrutador HTTP REST y WebSocket
│   │   ├── bubble/             # Gestor de Bubbles, Worktrees y Dev Servers
│   │   ├── calendar/           # Calendario de Handoffs, Daily Notes y Standup
│   │   ├── config/             # Carga y resolución central de datos (data/)
│   │   ├── git/                # Helpers de Git (status, diff, branch, log)
│   │   ├── installer/          # Registro de Windows y symlinks Unix (~/.local/bin)
│   │   ├── mcp/                # Servidor MCP JSON-RPC 2.0 nativo (29 herramientas base)
│   │   ├── notes/              # Notas personales en Markdown (tips, comandos, lecciones)
│   │   ├── obsidian/           # Búsqueda y lectura de Vaults de Obsidian
│   │   ├── project/            # Proyectos: fases, tareas, dependencias, esperas y enlace con bubbles
│   │   ├── pty/                # ConPTY (Windows) & POSIX PTY (macOS/Linux)
│   │   ├── session/            # Gestor de terminales, buffer circular y persistencia
│   │   ├── system/             # Monitor de CPU/RAM multiplataforma (Win32, sysctl, proc)
│   │   ├── vpn/                # Integración con Windscribe CLI
│   │   └── web/                # Orbit Cockpit Web (HTML/CSS/JS + xterm.js + marked)
│   └── README.md
├── installer/                  # Definición del Instalador Gráfico de Windows
│   └── Orbit-Setup.iss         # Script Inno Setup 6 (asistente de instalación por usuario)
├── scripts/                    # Scripts de Automatización y Developer Experience
│   ├── build-installer.ps1     # Compila el binario y empaqueta dist/Orbit-Setup.exe
│   ├── build-windows.ps1       # Compila orbit.exe y orbitw.exe con icono e información de versión
│   ├── install.sh              # Instalador universal en Bash para macOS y Linux
│   └── clean.ps1               # Limpieza de temporales, builds y logs
├── data/                       # [IGNORADO EN GIT] Almacenamiento central de runtime
│   ├── calendar_notes/         # Notas markdown diarias y handoffs_registry.json
│   ├── bubbles_metadata.json   # Metadatos, prioridades y orden de bubbles
│   ├── projects.json           # Proyectos, fases, tareas, dependencias y esperas
│   ├── sessions_state.json     # Historial persistente de terminales
│   └── server.config.json      # Configuración de puerto y token de la máquina
├── dist/                       # [IGNORADO EN GIT] Instalador empaquetado (Orbit-Setup.exe)
├── start-server.bat            # Lanzador rápido desde Windows
├── server.config.json.example  # Plantilla de configuración de ejemplo
├── .gitignore
├── CONTRIBUTING.md             # Guía de contribución
├── CODE_OF_CONDUCT.md         # Código de conducta
├── SECURITY.md                 # Política de seguridad y reporte de vulnerabilidades
└── CHANGELOG.md                # Historial de cambios y versiones
```

---

## 📱 Aplicación Móvil Android (Orbit Mobile)

La app de Android te da control total de tu estación de trabajo desde cualquier lugar con conexión local o túnel WireGuard/Tailscale.

### Avisos de agentes
En **Settings → Agent alerts**, el teléfono te avisa cuando un agente te necesita (permiso, pregunta o error), se traba, termina su tarea o termina su turno. Al tocar el aviso se abre la terminal de ese agente. Como Orbit no usa la nube, la app mantiene abierta la conexión a `/ws/events` con un servicio en primer plano. Para que siga conectada con la pantalla apagada, permite que Orbit funcione en segundo plano, sin optimización de batería. Cada tipo de aviso tiene su propio canal de notificación, así que puedes silenciar uno en los ajustes de Android. Requiere Orbit 2.0 en la PC.

### Compilar e Instalar APK
```bash
cd android
./gradlew assembleDebug
# El APK se genera en: android/app/build/outputs/apk/debug/app-debug.apk
```

---

## 🔒 Seguridad y Privacidad

- **Autenticación Bearer Obligatoria**: Todas las llamadas REST y Handshakes de WebSocket requieren token secreto.
- **Acceso Directo Sin Nube**: Sin dependencias de servicios externos ni telemetría.
- **Instalación Segura sin Elevación**: Diseñado para instalarse en `%LOCALAPPDATA%\Orbit` o `~/.local/bin` sin requerir permisos de Administrador ni root.

---

## 📜 Licencia

Distribuido bajo la Licencia **MIT**. Consulta el archivo [`LICENSE`](LICENSE) para más detalles.
