// ==========================================
// "📋 Tarea" tab: the task sheet of the open bubble (its TASK.md)
// ==========================================
// The file lives in the worktree (excluded from Git), so the agent working in the bubble reads the
// same text. GET /api/bubbles/{id}/task returns it with a hash; every save sends that hash back and
// the server answers 409 if the file changed meanwhile (the agent or another window saved). The
// "taskdoc" hint and returning to the tab reload it. Markdown is rendered with raw HTML escaped and
// only http(s)/mailto links, because the text can come from an external tracker.

let taskDocState = {
    bubbleId: '',
    doc: null,          // {content, hash, exists, checkboxes, checked, updatedAt, path}
    lastHandoff: null,
    editing: false,
    notesDirty: false,
    loading: false,
    seq: 0,
};

const TASKDOC_NOTES_ALIASES = ['notas de trabajo', 'notas', 'notes'];
const TASKDOC_NOTION_RE = /https?:\/\/[^\s<>()\]]*notion\.(?:so|site|com)\/[^\s<>()\]]*/i;

function taskDocAuthHeaders(json) {
    const token = serverInfo ? serverInfo.authToken : '';
    const h = token ? { 'Authorization': 'Bearer ' + token } : {};
    if (json) h['Content-Type'] = 'application/json';
    return h;
}

function taskDocSafeUrl(href) {
    const s = String(href || '').trim();
    return /^(https?:|mailto:)/i.test(s) ? s : '';
}

function taskDocNormalize(s) {
    return String(s || '').toLowerCase()
        .replace(/[áàä]/g, 'a').replace(/[éèë]/g, 'e').replace(/[íìï]/g, 'i')
        .replace(/[óòö]/g, 'o').replace(/[úùü]/g, 'u')
        .replace(/:\s*$/, '').replace(/\s+/g, ' ').trim();
}

const taskDocMarked = (typeof marked !== 'undefined' && marked.Marked) ? new marked.Marked({
    gfm: true,
    renderer: {
        html(token) { return escapeHtml(token.text || token.raw || ''); },
        link(token) {
            const text = this.parser.parseInline(token.tokens);
            const href = taskDocSafeUrl(token.href);
            if (!href) return text;
            const title = token.title ? ` title="${escapeHtml(token.title)}"` : '';
            return `<a href="${escapeHtml(href)}"${title} target="_blank" rel="noopener noreferrer">${text}</a>`;
        },
        image(token) {
            const href = taskDocSafeUrl(token.href);
            const label = escapeHtml(token.text || 'imagen');
            return href ? `<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">🖼️ ${label}</a>` : label;
        },
        checkbox(token) {
            return `<input type="checkbox" class="taskdoc-check"${token.checked ? ' checked' : ''}>`;
        },
    },
}) : null;

function taskDocRender(markdown) {
    if (!taskDocMarked) return `<pre>${escapeHtml(markdown)}</pre>`;
    try {
        return taskDocMarked.parse(String(markdown || ''));
    } catch (e) {
        return `<pre>${escapeHtml(markdown)}</pre>`;
    }
}

// ------------------------------------------
// Loading
// ------------------------------------------

function isTaskTabActive() {
    return typeof activeTab !== 'undefined' && activeTab === 'task';
}

async function loadTaskDoc(opts = {}) {
    if (!currentBubble) return;
    const id = currentBubble.id;
    if (taskDocState.bubbleId !== id) {
        taskDocState = { bubbleId: id, doc: null, lastHandoff: null, editing: false, notesDirty: false, loading: false, seq: taskDocState.seq };
        renderTaskDoc();
    }
    // Do not pull the text from under an open editor; the save detects the conflict instead.
    if (opts.fromEvent && (taskDocState.editing || taskDocState.notesDirty)) return;

    const seq = ++taskDocState.seq;
    taskDocState.loading = true;
    try {
        const res = await fetch(`/api/bubbles/${encodeURIComponent(id)}/task`, { headers: taskDocAuthHeaders() });
        if (seq !== taskDocState.seq || taskDocState.bubbleId !== id) return;
        if (!res.ok) {
            taskDocState.doc = null;
            renderTaskDocError(res.status === 404 ? 'La bubble ya no existe.' : `No se pudo leer TASK.md (HTTP ${res.status}).`);
            return;
        }
        const data = await res.json();
        taskDocState.doc = data.doc || null;
        taskDocState.lastHandoff = data.lastHandoff || null;
        renderTaskDoc();
    } catch (e) {
        if (seq === taskDocState.seq) renderTaskDocError('Orbit no responde.');
    } finally {
        if (seq === taskDocState.seq) taskDocState.loading = false;
    }
}

// Called on the "taskdoc" hint and when the window regains focus.
function onTaskDocChanged() {
    if (isTaskTabActive() && currentBubble) loadTaskDoc({ fromEvent: true });
}

document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') onTaskDocChanged();
});

// ------------------------------------------
// Saving
// ------------------------------------------

// save sends one change; on 409 it shows the current version and asks what to do.
async function taskDocSave(path, method, body, { onConflictRetry } = {}) {
    const id = taskDocState.bubbleId;
    try {
        const res = await fetch(`/api/bubbles/${encodeURIComponent(id)}/task${path}`, {
            method, headers: taskDocAuthHeaders(true), body: JSON.stringify(body),
        });
        const data = await res.json().catch(() => ({}));
        if (taskDocState.bubbleId !== id) return false;
        if (res.status === 409) {
            if (data.doc) taskDocState.doc = data.doc;
            if (onConflictRetry) {
                const overwrite = await appConfirm(
                    'TASK.md cambió desde que lo abriste (lo editó el agente de la bubble u otra ventana). ' +
                    '¿Guardas tu versión encima o descartas tus cambios y recargas?',
                    'El archivo cambió', 'Guardar mi versión', 'Descartar y recargar', true, '⚠️');
                if (overwrite) return onConflictRetry();
            } else {
                showToast('TASK.md cambió: se recargó la última versión.');
            }
            taskDocState.editing = false;
            taskDocState.notesDirty = false;
            renderTaskDoc();
            return false;
        }
        if (!res.ok) {
            appAlert(data.error || `HTTP ${res.status}`, 'No se pudo guardar la ficha', '❌');
            return false;
        }
        taskDocState.doc = data.doc;
        return true;
    } catch (e) {
        appAlert('Orbit no responde: no se guardó.', 'No se pudo guardar la ficha', '❌');
        return false;
    }
}

async function toggleTaskDocCheckbox(index, checked, input) {
    const doc = taskDocState.doc;
    if (!doc) return;
    input.disabled = true;
    const ok = await taskDocSave(`/checkboxes/${index}`, 'POST', { checked, baseHash: doc.hash });
    if (!ok) input.checked = !checked;
    input.disabled = false;
    if (ok) renderTaskDoc();
}

async function createTaskDoc() {
    const ok = await taskDocSave('/sections/description', 'PATCH', { body: '', baseHash: taskDocState.doc ? taskDocState.doc.hash : '' });
    if (ok) startTaskDocEdit();
}

function startTaskDocEdit() {
    taskDocState.editing = true;
    renderTaskDoc();
    const ta = document.getElementById('taskdoc-editor');
    if (ta) {
        ta.focus();
        ta.setSelectionRange(0, 0);
        ta.scrollTop = 0;
    }
}

function cancelTaskDocEdit() {
    taskDocState.editing = false;
    renderTaskDoc();
}

async function saveTaskDocEdit() {
    const ta = document.getElementById('taskdoc-editor');
    if (!ta || !taskDocState.doc) return;
    const content = ta.value;
    // On a conflict the dialog asks with the editor (and its text) still on screen.
    const ok = await taskDocSave('', 'PUT', { content, baseHash: taskDocState.doc.hash }, {
        onConflictRetry: () => taskDocSave('', 'PUT', { content }),
    });
    if (ok) {
        taskDocState.editing = false;
        renderTaskDoc();
        showToast('Ficha guardada');
    }
}

async function saveTaskDocNotes() {
    const ta = document.getElementById('taskdoc-notes-input');
    if (!ta || !taskDocState.doc) return;
    const body = ta.value;
    const btn = document.getElementById('taskdoc-notes-save');
    if (btn) btn.disabled = true;
    const ok = await taskDocSave('/sections/notes', 'PATCH', { body, baseHash: taskDocState.doc.hash }, {
        onConflictRetry: () => taskDocSave('/sections/notes', 'PATCH', { body }),
    });
    if (btn) btn.disabled = false;
    if (ok) {
        taskDocState.notesDirty = false;
        renderTaskDoc();
        showToast('Notas guardadas');
    }
}

function onTaskDocNotesInput() {
    taskDocState.notesDirty = true;
    const btn = document.getElementById('taskdoc-notes-save');
    if (btn) btn.hidden = false;
}

// ------------------------------------------
// Rendering
// ------------------------------------------

function taskDocNotesBody(content) {
    // Mirrors the server: the first "## Notas de trabajo" (or "## Notas") section, outside code fences.
    const lines = String(content || '').replace(/\r/g, '').split('\n');
    let inFence = false, start = -1, end = lines.length;
    for (let i = 0; i < lines.length; i++) {
        const l = lines[i];
        if (/^\s*(```|~~~)/.test(l)) { inFence = !inFence; continue; }
        if (inFence) continue;
        if (/^#{1,2} /.test(l)) {
            if (start >= 0) { end = i; break; }
            if (l.startsWith('## ') && TASKDOC_NOTES_ALIASES.includes(taskDocNormalize(l.slice(3)))) start = i;
        }
    }
    return start < 0 ? '' : lines.slice(start + 1, end).join('\n').trim();
}

// Folds the "- **Rama:** …" data list Orbit writes under the title: the bubble header already
// shows status, priority and branch.
function taskDocFoldBubbleData(root) {
    const h1 = root.querySelector(':scope > h1');
    const list = h1 && h1.nextElementSibling;
    if (!list || list.tagName !== 'UL') return;
    const items = Array.from(list.children);
    if (!items.length || !items.every(li => li.firstElementChild && li.firstElementChild.tagName === 'STRONG')) return;
    const details = document.createElement('details');
    details.className = 'taskdoc-bubble-data';
    const summary = document.createElement('summary');
    summary.textContent = 'Datos de la bubble';
    details.append(summary);
    list.replaceWith(details);
    details.append(list);
}

// Removes the notes section from the rendered sheet (it is edited in its own card).
function taskDocDetachNotes(root) {
    const heads = Array.from(root.querySelectorAll(':scope > h2'));
    const notes = heads.find(h => TASKDOC_NOTES_ALIASES.includes(taskDocNormalize(h.textContent)));
    if (!notes) return;
    let el = notes.nextElementSibling;
    notes.remove();
    while (el && !/^H[12]$/.test(el.tagName)) {
        const next = el.nextElementSibling;
        el.remove();
        el = next;
    }
}

function taskDocTicketUrl(link, content) {
    if (link && taskDocSafeUrl(link.url)) return link.url;
    const m = String(content || '').match(TASKDOC_NOTION_RE);
    return m ? m[0] : '';
}

function taskDocRelativeTime(iso) {
    const d = new Date(iso);
    if (isNaN(d)) return '';
    const mins = Math.round((Date.now() - d.getTime()) / 60000);
    if (mins < 1) return 'hace un momento';
    if (mins < 60) return `hace ${mins} min`;
    const hours = Math.round(mins / 60);
    if (hours < 24) return `hace ${hours} h`;
    return d.toLocaleString('es', { dateStyle: 'medium', timeStyle: 'short' });
}

function renderTaskDocError(msg) {
    const main = document.getElementById('taskdoc-main');
    if (main) main.innerHTML = `<div class="taskdoc-empty">⚠️ ${escapeHtml(msg)}</div>`;
}

function renderTaskDoc() {
    const pane = document.getElementById('tab-pane-task');
    if (!pane || !currentBubble) return;
    const doc = taskDocState.doc;
    const link = (typeof projectLinksByBubble !== 'undefined') ? projectLinksByBubble.get(currentBubble.id) : null;

    renderTaskDocToolbar(doc);
    renderTaskDocMain(doc);
    renderTaskDocSide(doc, link);
}

function renderTaskDocToolbar(doc) {
    const meta = document.getElementById('taskdoc-meta');
    const actions = document.getElementById('taskdoc-actions');
    if (!meta || !actions) return;
    if (!doc) {
        meta.textContent = 'Cargando…';
        actions.innerHTML = '';
        return;
    }
    meta.textContent = doc.exists
        ? `TASK.md · actualizado ${taskDocRelativeTime(doc.updatedAt)} · fuera de Git`
        : 'Sin TASK.md';
    if (taskDocState.editing) {
        actions.innerHTML = `
            <button class="btn btn-sm btn-ghost" onclick="cancelTaskDocEdit()">Cancelar</button>
            <button class="btn btn-sm btn-primary" onclick="saveTaskDocEdit()">💾 Guardar</button>`;
    } else if (doc.exists) {
        actions.innerHTML = `
            <button class="btn btn-sm btn-ghost" onclick="loadTaskDoc()" title="Volver a leer TASK.md">⟳</button>
            <button class="btn btn-sm" onclick="startTaskDocEdit()">✏️ Editar</button>`;
    } else {
        actions.innerHTML = '';
    }
}

function renderTaskDocMain(doc) {
    const main = document.getElementById('taskdoc-main');
    if (!main) return;
    if (!doc) {
        main.innerHTML = '<div class="taskdoc-empty">Cargando la ficha…</div>';
        return;
    }
    if (taskDocState.editing) {
        if (document.getElementById('taskdoc-editor')) return; // keep what is being typed
        main.innerHTML = '<textarea id="taskdoc-editor" class="taskdoc-editor" spellcheck="false"></textarea>';
        document.getElementById('taskdoc-editor').value = doc.content || '';
        return;
    }
    if (!doc.exists) {
        const ref = currentBubble ? currentBubble.name : 'la tarea';
        main.innerHTML = `
            <div class="taskdoc-empty">
                <div class="taskdoc-empty-icon">📋</div>
                <div class="taskdoc-empty-title">Esta bubble todavía no tiene ficha</div>
                <p>La ficha es el <code>TASK.md</code> de la bubble: la descripción, los criterios de aceptación y tus notas.
                   El agente que trabaja en la bubble también la lee.</p>
                <p>Para traer la descripción de Notion, pídele a Claude:<br>
                   <em>«trae la descripción de Notion de ${escapeHtml(ref)} a su bubble»</em></p>
                <button class="btn btn-sm btn-primary" onclick="createTaskDoc()">✏️ Crear ficha</button>
            </div>`;
        return;
    }

    const body = document.createElement('div');
    body.className = 'taskdoc-markdown';
    body.innerHTML = taskDocRender(doc.content);
    // Number the checkboxes before removing the notes, so the index matches the file.
    const boxes = Array.from(body.querySelectorAll('input.taskdoc-check'));
    const interactive = boxes.length === doc.checkboxes;
    boxes.forEach((box, i) => {
        box.dataset.index = String(i);
        const li = box.closest('li');
        if (li) li.classList.add('taskdoc-task', box.checked ? 'done' : 'open');
        if (!interactive) {
            box.disabled = true;
            box.title = 'Marca esta casilla desde ✏️ Editar';
            return;
        }
        box.addEventListener('change', () => {
            if (li) li.classList.toggle('done', box.checked);
            toggleTaskDocCheckbox(i, box.checked, box);
        });
    });
    taskDocDetachNotes(body);
    taskDocFoldBubbleData(body);
    main.replaceChildren(body);
}

function renderTaskDocSide(doc, link) {
    const side = document.getElementById('taskdoc-side');
    if (!side) return;
    if (!doc) { side.innerHTML = ''; return; }

    const cards = [];

    // Links: ticket, project task and PRs.
    const ticket = taskDocTicketUrl(link, doc.content);
    const rows = [];
    if (ticket) {
        const label = /notion\./i.test(ticket) ? 'Abrir en Notion' : 'Abrir el ticket';
        rows.push(`<a class="taskdoc-link" href="${escapeHtml(ticket)}" target="_blank" rel="noopener noreferrer">🔗 ${label} ↗</a>`);
    }
    if (link) {
        const phase = link.phaseName ? ` · ${escapeHtml(link.phaseName)}` : '';
        const ticketId = link.externalId ? ` (${escapeHtml(link.externalId)})` : '';
        rows.push(`<button class="taskdoc-link" onclick="openProjectsPanelAt('${escapeHtml(link.projectId)}', '${escapeHtml(link.taskKey)}')"
                     title="Abrir en Proyectos">
                     <span class="pj-dot" style="background:${projectSafeColor(link.color)}"></span>
                     ${escapeHtml(link.shortName || link.name)}${phase} · ${escapeHtml(link.taskKey)}${ticketId}</button>`);
    }
    const gh = (typeof githubEntryFor === 'function') ? githubEntryFor(currentBubble) : null;
    if (gh) {
        githubSortedPRs(gh.prs).forEach(pr => {
            const state = githubPRState(pr);
            const url = GITHUB_PR_URL_RE.test(pr.url || '') ? pr.url : '';
            const text = `🔀 #${escapeHtml(String(pr.number))} · ${escapeHtml(GITHUB_STATE_LABEL[state] || state)}`;
            rows.push(url
                ? `<a class="taskdoc-link" href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer" title="${escapeHtml(pr.title || '')}">${text} ↗</a>`
                : `<span class="taskdoc-link">${text}</span>`);
        });
    } else if (typeof githubPRsReport !== 'undefined' && !githubPRsReport.enabled) {
        rows.push('<span class="taskdoc-hint">Las PRs aparecen aquí con el plugin «PRs de GitHub».</span>');
    }
    if (rows.length) cards.push(taskDocCard('🔗 Enlaces', rows.join('')));

    // Progress of the checkboxes.
    if (doc.checkboxes > 0) {
        const pct = Math.round((doc.checked / doc.checkboxes) * 100);
        cards.push(taskDocCard('✅ Avance', `
            <div class="taskdoc-progress"><div class="taskdoc-progress-fill" style="width:${pct}%"></div></div>
            <div class="taskdoc-progress-text">${doc.checked} de ${doc.checkboxes} casillas marcadas</div>`));
    }

    // Last handoff of this bubble.
    const h = taskDocState.lastHandoff;
    if (h) {
        const st = { completed: '✅ Completada', in_progress: '⚡ En curso', blocked: '⛔ Bloqueada' }[h.status] || escapeHtml(h.status || '');
        const pending = String(h.pending || '').trim();
        const summary = String(h.summary || '').trim();
        cards.push(taskDocCard('🌙 Último handoff', `
            <div class="taskdoc-handoff-meta">${escapeHtml(h.date)} ${escapeHtml(h.time || '')} · ${st}</div>
            ${pending ? `<div class="taskdoc-handoff-label">Pendiente</div><div class="taskdoc-markdown taskdoc-small">${taskDocRender(pending)}</div>` : ''}
            ${summary ? `<details class="taskdoc-handoff-done"><summary>Lo que se hizo</summary><div class="taskdoc-markdown taskdoc-small">${taskDocRender(summary)}</div></details>` : ''}`));
    }

    // Working notes, edited here.
    if (doc.exists && !taskDocState.editing) {
        cards.push(taskDocCard('📝 Notas de trabajo', `
            <textarea id="taskdoc-notes-input" class="taskdoc-notes" rows="6" spellcheck="false"
                placeholder="Decisiones, comandos, dudas… Se guardan en la sección «Notas de trabajo» del TASK.md."
                oninput="onTaskDocNotesInput()"></textarea>
            <button id="taskdoc-notes-save" class="btn btn-sm btn-primary" hidden onclick="saveTaskDocNotes()">💾 Guardar notas</button>`));
    }

    // A re-render (new PRs, project links…) must not drop notes being typed.
    const typing = document.getElementById('taskdoc-notes-input');
    const draft = taskDocState.notesDirty && typing ? typing.value : null;
    side.innerHTML = cards.join('');
    const notes = document.getElementById('taskdoc-notes-input');
    if (notes) notes.value = draft !== null ? draft : taskDocNotesBody(doc.content);
    const saveBtn = document.getElementById('taskdoc-notes-save');
    if (saveBtn && draft !== null) saveBtn.hidden = false;
}

function taskDocCard(title, html) {
    return `<section class="taskdoc-card"><h3 class="taskdoc-card-title">${title}</h3>${html}</section>`;
}

// Opens the Projects panel on a task (from the "Enlaces" card).
function openProjectsPanelAt(projectId, taskKey) {
    if (typeof projectsSelectedId !== 'undefined') projectsSelectedId = projectId;
    if (typeof openProjectsPanel === 'function') openProjectsPanel();
}
