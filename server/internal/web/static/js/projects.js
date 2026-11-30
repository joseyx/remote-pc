// ==========================================
// Projects: phases, tasks, dependencies and waits linked to bubbles
// ==========================================
// The daemon keeps the projects (GET /api/projects, /api/projects/{id}) and publishes a
// {"type":"projects"} hint on /ws/events whenever one changes. The header badge counts the tasks
// ready to start across projects; the side panel shows one project at a time. Text that comes from
// the tracker is always set with textContent (pjEl), never parsed as HTML.

const PROJECTS_SELECTED_KEY = 'orbit.projects.selected';
const PROJECTS_REFRESH_MS = 10 * 60 * 1000; // waits expire with the date even when nothing changes
const PROJECT_STATUS = {
    pending:     { label: 'Pendiente',   icon: '⏳' },
    in_progress: { label: 'En curso',    icon: '⚡' },
    review:      { label: 'En revisión', icon: '🚀' },
    done:        { label: 'Hecha',       icon: '✅' },
    blocked:     { label: 'Bloqueada',   icon: '⛔' },
};

let projectsList = [];
let projectsReadyCount = 0;
let projectsAvailable = true;
let projectView = null;
let projectsListSeq = 0;
let projectViewSeq = 0;
let projectsSelectedId = projectsReadStored();
const projectsCollapsed = new Set(); // "<project>/<section>" collapsed by the user
const projectsBusy = new Set();      // pjBusyKey(project, task) with a request in flight
let projectWaitDraft = null;         // { key, reason, until } while a wait editor is open
let projectFocus = null;             // { key, until, scrolled }: task highlighted from a sidebar chip
const PROJECT_FOCUS_MS = 3000;

// Task keys are unique per project only ("F0-01" can exist in two projects).
function pjBusyKey(projectId, key) {
    return projectId + '/' + key;
}

function projectsReadStored() {
    try { return localStorage.getItem(PROJECTS_SELECTED_KEY) || ''; } catch (e) { return ''; }
}

function projectsHeaders(json) {
    const token = serverInfo ? serverInfo.authToken : '';
    return {
        ...(json ? { 'Content-Type': 'application/json' } : {}),
        ...(token ? { 'Authorization': 'Bearer ' + token } : {})
    };
}

function pjEl(tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined && text !== null) el.textContent = text;
    return el;
}

// Project colors go into style attributes: only #rrggbb is let through (the server validates too).
function projectSafeColor(c) {
    return /^#[0-9a-f]{6}$/i.test(c || '') ? c : '#64748b';
}

function pjColorDot(color) {
    const dot = pjEl('span', 'pj-dot');
    dot.style.background = projectSafeColor(color);
    return dot;
}

// Only absolute http(s) links are rendered as links (they open in a new tab).
function pjSafeUrl(u) {
    return /^https?:\/\//i.test(u || '') ? u : '';
}

function pjLink(text, url, className) {
    const safe = pjSafeUrl(url);
    const el = pjEl(safe ? 'a' : 'span', className, text);
    if (safe) {
        el.href = safe;
        el.target = '_blank';
        el.rel = 'noopener noreferrer';
    }
    return el;
}

function initProjectsPanel() {
    refreshProjects();
    setInterval(refreshProjects, PROJECTS_REFRESH_MS);
    document.addEventListener('keydown', (e) => {
        // A dialog opened from the panel handles its own Escape first.
        if (e.key === 'Escape' && isProjectsPanelOpen() && !(typeof customDialogResolver !== 'undefined' && customDialogResolver)) {
            closeProjectsPanel();
        }
    });
    document.addEventListener('mousedown', (e) => {
        if (!isProjectsPanelOpen()) return;
        const panel = document.getElementById('projects-panel');
        const btn = document.getElementById('header-projects-btn');
        if (panel.contains(e.target) || (btn && btn.contains(e.target)) || e.target.closest('.modal-overlay, #toast, #command-palette-modal')) return;
        closeProjectsPanel();
    });
}

function isProjectsPanelOpen() {
    const panel = document.getElementById('projects-panel');
    return !!panel && !panel.hidden;
}

function toggleProjectsPanel() {
    if (isProjectsPanelOpen()) closeProjectsPanel();
    else openProjectsPanel();
}

function openProjectsPanel() {
    const panel = document.getElementById('projects-panel');
    if (!panel) return;
    if (typeof closeClickUpInbox === 'function') closeClickUpInbox();
    panel.hidden = false;
    renderProjectsPanel();
    refreshProjects();
}

function closeProjectsPanel() {
    const panel = document.getElementById('projects-panel');
    if (panel) panel.hidden = true;
    projectWaitDraft = null;
}

// Called by the live channel when the bubble list changed: the sidebar's project links, the panel's
// bubble chips and its "Crear bubble" buttons follow (one list request, plus the open project).
function onProjectsBubblesChanged() {
    refreshProjects();
}

// Opens the panel on a project with one task highlighted (the sidebar's project chips).
function openProjectAtTask(projectId, taskKey) {
    if (projectId && projectId !== projectsSelectedId) {
        projectsSelectedId = projectId;
        try { localStorage.setItem(PROJECTS_SELECTED_KEY, projectId); } catch (e) { /* kept in memory */ }
        projectView = null;
        projectWaitDraft = null;
    }
    const focus = taskKey ? { key: taskKey, until: Date.now() + PROJECT_FOCUS_MS, scrolled: false } : null;
    projectFocus = focus;
    openProjectsPanel();
    if (!focus) return;
    // Drop this highlight when its window ends; a later chip click owns its own (and its timer).
    setTimeout(() => {
        if (projectFocus !== focus) return;
        projectFocus = null;
        document.querySelectorAll('.pj-task.is-focused').forEach(r => r.classList.remove('is-focused'));
    }, PROJECT_FOCUS_MS + 50);
}

async function refreshProjects() {
    const seq = ++projectsListSeq;
    try {
        const res = await fetch('/api/projects', { headers: projectsHeaders(false) });
        if (seq !== projectsListSeq) return;
        if (res.status === 503) {
            // projects.json could not be read: the feature is off until the daemon restarts.
            projectsAvailable = false;
            projectsList = [];
            projectsReadyCount = 0;
        } else if (!res.ok) {
            // 401 (token rotated), a restart in progress…: keep what is on screen; the next hint or
            // the periodic refresh tries again.
            return;
        }
        let links = [];
        if (res.ok) {
            const data = await res.json();
            if (seq !== projectsListSeq) return;
            projectsAvailable = true;
            projectsList = Array.isArray(data.projects) ? data.projects : [];
            projectsReadyCount = Number(data.readyCount) || 0;
            links = Array.isArray(data.bubbleLinks) ? data.bubbleLinks : [];
        }
        renderProjectsBadge();
        if (typeof setProjectSidebarData === 'function') setProjectSidebarData(projectsList, links);
        if (isProjectsPanelOpen()) await loadProjectView();
    } catch (e) { /* daemon unreachable: keep what is on screen */ }
}

function renderProjectsBadge() {
    const badge = document.getElementById('header-projects-badge');
    const btn = document.getElementById('header-projects-btn');
    if (badge) {
        badge.textContent = projectsReadyCount > 99 ? '99+' : String(projectsReadyCount);
        badge.hidden = projectsReadyCount === 0;
    }
    if (btn) {
        btn.title = projectsReadyCount
            ? `Proyectos: ${projectsReadyCount} tarea(s) lista(s) para empezar`
            : 'Proyectos: fases, dependencias y tareas listas para empezar';
    }
}

function currentProjectId() {
    if (projectsList.some(p => p.id === projectsSelectedId)) return projectsSelectedId;
    return projectsList.length ? projectsList[0].id : '';
}

function selectProject(id) {
    projectsSelectedId = id;
    try { localStorage.setItem(PROJECTS_SELECTED_KEY, id); } catch (e) { /* kept in memory */ }
    projectView = null;
    projectWaitDraft = null;
    renderProjectsPanel();
    loadProjectView();
}

async function loadProjectView() {
    const id = currentProjectId();
    const seq = ++projectViewSeq;
    if (!id) {
        projectView = null;
        renderProjectsPanel();
        return;
    }
    try {
        const res = await fetch(`/api/projects/${encodeURIComponent(id)}`, { headers: projectsHeaders(false) });
        if (seq !== projectViewSeq) return;
        if (!res.ok) return;
        const data = await res.json();
        if (seq !== projectViewSeq) return;
        projectView = data;
        // Re-rendering would wipe the field being typed in: the editor's Save/Cancel renders it.
        const focused = document.activeElement;
        if (projectWaitDraft && focused && focused.closest && focused.closest('.pj-wait-editor')) return;
        renderProjectsPanel();
    } catch (e) { /* keep what is on screen */ }
}

function pjDateLabel(raw) {
    const d = new Date(raw);
    if (!raw || isNaN(d.getTime()) || d.getFullYear() < 2000) return 'nunca';
    return d.toLocaleString('es', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}

function pjProgressBar(c) {
    const bar = pjEl('div', 'pj-progress');
    const total = c.total || 0;
    const pct = (n) => total ? `${(100 * n / total).toFixed(1)}%` : '0%';
    const done = pjEl('span', 'pj-progress-done');
    done.style.width = pct(c.done || 0);
    const active = pjEl('span', 'pj-progress-active');
    active.style.width = pct((c.inProgress || 0) + (c.review || 0));
    bar.append(done, active);
    bar.title = pjCountsText(c);
    return bar;
}

function pjCountsText(c) {
    const parts = [`${c.done || 0}/${c.total || 0} hechas`];
    if (c.inProgress) parts.push(`${c.inProgress} en curso`);
    if (c.review) parts.push(`${c.review} en revisión`);
    if (c.blocked) parts.push(`${c.blocked} bloqueada(s)`);
    if (c.ready) parts.push(`${c.ready} lista(s)`);
    return parts.join(' · ');
}

function renderProjectsPanel() {
    renderProjectsSelector();
    const content = document.getElementById('projects-content');
    if (!content) return;
    content.replaceChildren();

    if (!projectsAvailable) {
        content.appendChild(pjEl('div', 'pj-empty is-error', 'Los proyectos no están disponibles: el daemon no pudo leer projects.json (revisa su log).'));
        return;
    }
    if (!projectsList.length) {
        const empty = pjEl('div', 'pj-empty');
        empty.appendChild(pjEl('p', '', 'Aún no hay proyectos.'));
        empty.appendChild(pjEl('p', '', 'Pídele a tu agente que importe uno con la herramienta MCP save_project (a partir del plan o del tracker del equipo) y que lo mantenga al día con sync_project_tasks.'));
        content.appendChild(empty);
        return;
    }
    const v = projectView;
    if (!v || v.id !== currentProjectId()) {
        content.appendChild(pjEl('div', 'pj-empty', 'Cargando…'));
        return;
    }
    content.appendChild(renderProjectSummary(v));

    const byKey = {};
    (v.tasks || []).forEach(t => { byKey[t.key] = t; });
    const ready = (v.readyTasks || []).map(k => byKey[k]).filter(Boolean);
    content.appendChild(renderProjectSection(v, 'ready', `✅ Listas para empezar (${ready.length})`, null, ready,
        'Ninguna por ahora: todas esperan dependencias, una espera o ya empezaron.'));

    (v.phases || []).forEach(ph => {
        const tasks = (v.tasks || []).filter(t => !t.external && t.phaseId === ph.id);
        content.appendChild(renderProjectSection(v, 'phase:' + ph.id, ph.name || ph.id, ph, tasks, 'Sin tareas en esta fase.'));
    });
    const external = (v.tasks || []).filter(t => t.external);
    if (external.length) {
        content.appendChild(renderProjectSection(v, 'external', `🔗 Externas (${external.length})`, null, external, ''));
    }
    if (projectFocus) focusProjectTask(content);
}

// Highlights the focused task's row in its phase (the last row with that key: the ready list comes
// first), opening its section. It scrolls there once; re-renders within the window keep the
// highlight, since the panel is rebuilt when fresh data arrives.
function focusProjectTask(content) {
    if (Date.now() > projectFocus.until) {
        projectFocus = null;
        return;
    }
    const rows = [...content.querySelectorAll('.pj-task')].filter(r => r.dataset.key === projectFocus.key);
    const row = rows[rows.length - 1];
    if (!row) return;
    const section = row.closest('details');
    if (section && !section.open) section.open = true;
    row.classList.add('is-focused');
    if (!projectFocus.scrolled) {
        projectFocus.scrolled = true;
        row.scrollIntoView({ block: 'center' });
    }
}

function renderProjectsSelector() {
    const sel = document.getElementById('projects-select');
    if (!sel) return;
    const id = currentProjectId();
    sel.replaceChildren();
    projectsList.forEach(p => {
        const opt = pjEl('option', '', p.totals && p.totals.ready ? `${p.name} · ${p.totals.ready} lista(s)` : p.name);
        opt.value = p.id;
        sel.appendChild(opt);
    });
    sel.value = id;
    sel.disabled = projectsList.length < 2;
}

function renderProjectSummary(v) {
    const box = pjEl('div', 'pj-summary');
    const title = pjEl('div', 'pj-summary-title');
    title.appendChild(pjColorDot(v.color));
    title.appendChild(pjLink(v.name, v.url, 'pj-summary-name'));
    title.appendChild(pjEl('span', 'pj-chip', v.workspace));
    box.appendChild(title);
    if (!v.workspaceFound) {
        box.appendChild(pjEl('div', 'pj-warning', `⚠️ El workspace «${v.workspace}» no está registrado en Orbit: no se pueden enlazar ni crear bubbles.`));
    }
    if (v.description) box.appendChild(pjEl('div', 'pj-summary-desc', v.description));
    box.appendChild(pjProgressBar(v.totals || {}));
    box.appendChild(pjEl('div', 'pj-summary-meta', `${pjCountsText(v.totals || {})} · Última sincronización: ${pjDateLabel(v.lastSyncAt)}`));
    return box;
}

function renderProjectSection(v, sectionId, title, phase, tasks, emptyText) {
    const key = v.id + '/' + sectionId;
    const details = pjEl('details', 'pj-section');
    details.open = !projectsCollapsed.has(key);
    details.addEventListener('toggle', () => {
        if (details.open) projectsCollapsed.delete(key);
        else projectsCollapsed.add(key);
    });

    const summary = pjEl('summary', 'pj-section-head');
    summary.appendChild(pjEl('span', 'pj-section-title', title));
    if (phase) {
        summary.appendChild(pjProgressBar(phase.progress || {}));
        summary.appendChild(pjEl('span', 'pj-section-count', pjCountsText(phase.progress || {})));
    }
    details.appendChild(summary);

    if (phase) {
        const meta = [];
        if (phase.branchPrefix) meta.push(`ramas ${phase.branchPrefix}/`);
        if (phase.baseBranch) meta.push(`desde ${phase.baseBranch}`);
        if (meta.length) details.appendChild(pjEl('div', 'pj-phase-meta', meta.join(' ')));
        if ((phase.exitCriteria || []).length) {
            const ul = pjEl('ul', 'pj-criteria');
            phase.exitCriteria.forEach(c => ul.appendChild(pjEl('li', '', c)));
            details.appendChild(ul);
        }
    }
    if (!tasks.length && emptyText) details.appendChild(pjEl('div', 'pj-section-empty', emptyText));
    tasks.forEach(t => details.appendChild(renderProjectTaskRow(v, t)));
    return details;
}

function renderProjectTaskRow(v, t) {
    const row = pjEl('div', 'pj-task');
    row.dataset.key = t.key;
    if (t.ready) row.classList.add('is-ready');
    if (t.status === 'done') row.classList.add('is-done');
    if (t.waiting) row.classList.add('is-waiting');

    const main = pjEl('div', 'pj-task-main');
    main.appendChild(pjEl('code', 'pj-task-key', t.key));
    if (t.externalId) main.appendChild(pjLink(t.externalId, t.url, 'pj-task-ext'));
    const title = pjEl('span', 'pj-task-title', t.title);
    if (t.summary) title.title = t.summary;
    main.appendChild(title);
    row.appendChild(main);

    const meta = pjEl('div', 'pj-task-meta');
    meta.appendChild(renderProjectStatusSelect(v, t));
    if (t.externalStatus) meta.appendChild(pjEl('span', 'pj-ext-status', t.externalStatus));
    if ((t.dependsOn || []).length) meta.appendChild(renderProjectDeps(t));
    meta.appendChild(renderProjectWaitChip(v, t));
    const action = renderProjectBubbleAction(v, t);
    if (action) meta.appendChild(action);
    row.appendChild(meta);

    if (projectWaitDraft && projectWaitDraft.key === t.key) row.appendChild(renderProjectWaitEditor(v, t));
    return row;
}

function renderProjectStatusSelect(v, t) {
    const sel = pjEl('select', 'pj-status pj-status-' + t.status);
    Object.entries(PROJECT_STATUS).forEach(([value, info]) => {
        const opt = pjEl('option', '', `${info.icon} ${info.label}`);
        opt.value = value;
        sel.appendChild(opt);
    });
    sel.value = t.status;
    sel.title = t.externalStatus ? `En el tracker: «${t.externalStatus}». El próximo sync puede cambiarlo.` : 'Estado de la tarea';
    sel.disabled = projectsBusy.has(pjBusyKey(v.id, t.key));
    sel.onchange = () => patchProjectTask(v.id, t.key, { status: sel.value });
    return sel;
}

// A dependency may name a task by key or by external ID (the server resolves it the same way).
function pjFindTask(ref) {
    const r = (ref || '').toLowerCase();
    const tasks = (projectView && projectView.tasks) || [];
    return tasks.find(x => x.key.toLowerCase() === r) || tasks.find(x => (x.externalId || '').toLowerCase() === r);
}

function renderProjectDeps(t) {
    const box = pjEl('span', 'pj-deps');
    box.appendChild(pjEl('span', 'pj-deps-label', 'Depende de'));
    t.dependsOn.forEach(dep => {
        const chip = pjEl('span', 'pj-dep', dep);
        const target = pjFindTask(dep);
        if (!target) {
            chip.classList.add('is-unknown');
            chip.title = 'No está en el proyecto';
        } else if (target.status !== 'done') {
            chip.classList.add('is-unmet');
            chip.title = `${target.title} · todavía no está hecha`;
        } else {
            chip.classList.add('is-met');
            chip.title = `${target.title} · hecha`;
        }
        box.appendChild(chip);
    });
    return box;
}

function renderProjectWaitChip(v, t) {
    if (!t.wait) {
        const add = pjEl('button', 'btn btn-sm pj-wait-add', '⏸ Espera');
        add.title = 'Poner la tarea en espera (motivo y fecha opcional)';
        add.onclick = () => openProjectWaitEditor(t);
        return add;
    }
    let text = '⏸ ' + (t.wait.reason || 'En espera');
    if (t.wait.until) text += ` · hasta ${t.wait.until}`;
    const chip = pjEl('button', 'pj-wait-chip' + (t.waiting ? ' is-active' : ' is-expired'), text);
    chip.title = t.waiting ? 'En espera: no cuenta como lista. Clic para editar.' : 'Espera vencida: ya no la retiene. Clic para editar.';
    chip.onclick = () => openProjectWaitEditor(t);
    return chip;
}

function openProjectWaitEditor(t) {
    projectWaitDraft = { key: t.key, reason: t.wait ? t.wait.reason || '' : '', until: t.wait ? t.wait.until || '' : '' };
    renderProjectsPanel();
}

function renderProjectWaitEditor(v, t) {
    const form = pjEl('div', 'pj-wait-editor');
    const reason = pjEl('input', 'form-control');
    reason.placeholder = 'Motivo (p. ej. esperando acceso)';
    reason.maxLength = 200;
    reason.value = projectWaitDraft.reason;
    reason.oninput = () => { projectWaitDraft.reason = reason.value; };
    const until = pjEl('input', 'form-control');
    until.type = 'date';
    until.value = projectWaitDraft.until;
    until.title = 'Hasta (opcional): la tarea vuelve a estar lista después de esta fecha';
    until.oninput = () => { projectWaitDraft.until = until.value; };
    const save = pjEl('button', 'btn btn-sm btn-primary', 'Guardar');
    save.onclick = () => {
        if (!reason.value.trim() && !until.value) return appAlert('Escribe un motivo o una fecha para la espera.', 'Proyectos');
        patchProjectTask(v.id, t.key, { wait: { reason: reason.value.trim(), until: until.value } }, true);
    };
    const cancel = pjEl('button', 'btn btn-sm', 'Cancelar');
    cancel.onclick = () => { projectWaitDraft = null; renderProjectsPanel(); };
    form.append(reason, until, save);
    if (t.wait) {
        const clear = pjEl('button', 'btn btn-sm', 'Quitar espera');
        clear.onclick = () => patchProjectTask(v.id, t.key, { wait: null }, true);
        form.appendChild(clear);
    }
    form.appendChild(cancel);
    setTimeout(() => { if (document.activeElement === document.body) reason.focus(); }, 0);
    return form;
}

function renderProjectBubbleAction(v, t) {
    if (t.bubble) {
        const chip = pjEl('button', 'pj-bubble-chip', '🫧 ' + (t.bubble.branch || t.bubble.name));
        if (t.bubble.devRunning) chip.appendChild(pjEl('span', 'pj-dev', '●DEV'));
        chip.title = `Abrir la bubble ${t.bubble.name}`;
        chip.onclick = () => openProjectBubble(t.bubble.id);
        return chip;
    }
    if (t.external || !v.workspaceFound || t.status === 'done') return null;
    const btn = pjEl('button', 'btn btn-sm pj-create-bubble', projectsBusy.has(pjBusyKey(v.id, t.key)) ? 'Creando…' : '▶ Crear bubble');
    btn.disabled = projectsBusy.has(pjBusyKey(v.id, t.key));
    btn.title = t.plannedBranch ? `Crea la rama ${t.plannedBranch} desde ${t.plannedBase}` : 'Crear la bubble de la tarea';
    btn.onclick = () => createProjectTaskBubble(v, t);
    return btn;
}

function openProjectBubble(id) {
    const b = (typeof allBubbles !== 'undefined' ? allBubbles : []).find(x => x.id === id);
    if (!b) {
        showToast('La bubble todavía no aparece en la lista; actualizando…');
        if (typeof fetchBubbles === 'function') fetchBubbles();
        return;
    }
    closeProjectsPanel();
    if (activeFilter !== 'all' && activeFilter !== b.workspace) setWorkspaceFilter(b.workspace);
    selectBubble(id);
}

async function patchProjectTask(projectId, key, body, closeEditor) {
    projectsBusy.add(pjBusyKey(projectId, key));
    renderProjectsPanel();
    try {
        const res = await fetch(`/api/projects/${encodeURIComponent(projectId)}/tasks/${encodeURIComponent(key)}`, {
            method: 'PATCH',
            headers: projectsHeaders(true),
            body: JSON.stringify(body)
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
        if (closeEditor) projectWaitDraft = null;
        if (data && data.id === projectId) projectView = data;
    } catch (e) {
        appAlert('No se pudo actualizar la tarea: ' + (e.message || e), 'Proyectos');
    } finally {
        projectsBusy.delete(pjBusyKey(projectId, key));
        renderProjectsPanel();
        refreshProjects(); // badge
    }
}

async function createProjectTaskBubble(v, t) {
    const branch = t.plannedBranch || t.externalId || t.key;
    const base = t.plannedBase ? ` desde ${t.plannedBase}` : '';
    const ok = await appConfirm(
        `Se creará la rama ${branch}${base} en el workspace ${v.workspace}, con un TASK.md con el título, resumen y enlace de la tarea.`,
        `Crear bubble para ${t.key}`, 'Crear bubble', 'Cancelar', false, '🫧');
    if (!ok) return;
    projectsBusy.add(pjBusyKey(v.id, t.key));
    renderProjectsPanel();
    showToast(`Creando la bubble de ${t.key}…`);
    try {
        const res = await fetch(`/api/projects/${encodeURIComponent(v.id)}/tasks/${encodeURIComponent(t.key)}/bubble`, {
            method: 'POST',
            headers: projectsHeaders(true),
            body: JSON.stringify({ spawnSession: false })
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
        showToast(`🫧 Bubble creada: ${(data.bubble && data.bubble.branch) || branch}`);
        if (typeof fetchBubbles === 'function') await fetchBubbles();
    } catch (e) {
        appAlert('No se pudo crear la bubble: ' + (e.message || e), 'Proyectos');
    } finally {
        projectsBusy.delete(pjBusyKey(v.id, t.key));
        await loadProjectView();
    }
}
