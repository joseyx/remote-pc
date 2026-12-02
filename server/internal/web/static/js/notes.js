// ==========================================
// "💡 Notas" tab: personal notes (tips, commands, lessons worth keeping across projects)
// ==========================================
// Each note is a Markdown file in <data>/notes, written from here or by an agent through the MCP
// tools (save_note, append_note). GET /api/notes lists them (search and tag filter run on the
// server). An edit remembers the hash of the version it started from and sends it back as baseHash,
// so a tip an agent appended meanwhile is never overwritten silently (409). The "notes" hint and
// returning to the window reload the list. Markdown goes through taskDocRender (raw HTML escaped,
// only http(s)/mailto links); ids reach handlers through data-* attributes, never inline JavaScript.

let notesState = {
    list: [],
    tags: [],
    dir: '',
    query: '',
    tag: '',
    selectedId: '',
    note: null,          // {id, title, tags, body, created, updated, hash, path}
    error: '',
    loaded: false,
    editing: false,
    isNew: false,
    editBaseHash: '',    // version the editor started from
    editOriginal: null,  // {title, tags, body} as the editor opened, to detect unsaved changes
    saving: false,
    listSeq: 0,
    noteSeq: 0,
};
let notesSearchTimer = null;

function isNotesTabActive() {
    return typeof activeTab !== 'undefined' && activeTab === 'notes';
}

// Notes are not tied to a bubble: with one open they are its "💡 Notas" tab; without one they are
// shown on their own ("notes-only": the bubble's bar and tabs are hidden) until a bubble is picked
// or the view is closed.
function openNotesView() {
    const cont = document.getElementById('active-bubble-container');
    if (!currentBubble && cont) {
        const empty = document.getElementById('workspace-empty-view');
        if (empty) empty.style.display = 'none';
        cont.style.display = 'flex';
        cont.classList.add('notes-only');
    }
    switchWorkspaceTab('notes');
}

async function closeNotesOnlyView() {
    if (notesState.editing && !(await notesLeaveEdit())) return;
    if (notesState.editing) notesEndEdit();
    showWorkspaceEmptyView();
}

async function notesRequest(path, method = 'GET', body) {
    const opts = { method, headers: taskDocAuthHeaders(body !== undefined) };
    if (body !== undefined) opts.body = JSON.stringify(body);
    const res = await fetch(path, opts);
    const data = await res.json().catch(() => ({}));
    return { ok: res.ok, status: res.status, data };
}

function notesNotePath(id) {
    return `/api/notes/${encodeURIComponent(id)}`;
}

// ------------------------------------------
// Loading
// ------------------------------------------

async function loadNotesView() {
    initNotesView();
    renderNotesSidebar();
    if (!notesState.editing) renderNoteMain();
    await refreshNotesList();
    if (notesState.editing) return; // never pull the text from under the open editor
    if (!notesState.selectedId && notesState.list.length) notesState.selectedId = notesState.list[0].id;
    await loadSelectedNote();
}

async function refreshNotesList() {
    const seq = ++notesState.listSeq;
    const q = new URLSearchParams();
    if (notesState.query) q.set('q', notesState.query);
    if (notesState.tag) q.set('tag', notesState.tag);
    const qs = q.toString();
    try {
        const { ok, status, data } = await notesRequest('/api/notes' + (qs ? '?' + qs : ''));
        if (seq !== notesState.listSeq) return;
        if (ok) {
            notesState.list = data.notes || [];
            notesState.tags = data.tags || [];
            notesState.dir = data.dir || '';
            notesState.error = '';
        } else {
            notesState.error = data.error || `No se pudieron leer las notas (HTTP ${status}).`;
        }
    } catch (e) {
        if (seq !== notesState.listSeq) return;
        notesState.error = 'Orbit no responde.';
    }
    notesState.loaded = true;
    renderNotesSidebar();
}

async function loadSelectedNote() {
    const id = notesState.selectedId;
    if (!id) {
        notesState.note = null;
        renderNoteMain();
        return;
    }
    const seq = ++notesState.noteSeq;
    try {
        const { ok, status, data } = await notesRequest(notesNotePath(id));
        if (seq !== notesState.noteSeq || notesState.editing || notesState.selectedId !== id) return;
        if (ok) {
            notesState.note = data.note;
        } else {
            notesState.note = null;
            notesState.selectedId = '';
            showToast(status === 404 ? 'La nota ya no existe.' : (data.error || `No se pudo leer la nota (HTTP ${status}).`));
            renderNotesSidebar();
        }
    } catch (e) {
        if (seq !== notesState.noteSeq) return;
        showToast('Orbit no responde.');
    }
    renderNoteMain();
}

// Called on the "notes" hint and when the window regains focus.
function onNotesChanged() {
    if (!isNotesTabActive()) return;
    refreshNotesList();
    if (notesState.editing) {
        if (!notesState.isNew) checkEditedNoteChanged();
        return;
    }
    loadSelectedNote();
}

// While editing, a change to the same note (an agent appended a tip) only shows a warning: the
// draft stays, and saving asks what to keep.
async function checkEditedNoteChanged() {
    const id = notesState.selectedId;
    try {
        const { ok, data } = await notesRequest(notesNotePath(id));
        if (!notesState.editing || notesState.selectedId !== id) return;
        const banner = document.getElementById('notes-edit-banner');
        if (banner) banner.hidden = !(ok && data.note && data.note.hash !== notesState.editBaseHash);
    } catch (e) { /* the save reports it */ }
}

document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') onNotesChanged();
});

// ------------------------------------------
// Rendering
// ------------------------------------------

function notesTagChip(name, extraClass = '', count) {
    const active = name === notesState.tag ? ' active' : '';
    const n = count !== undefined ? ` <span class="notes-tag-count">${count}</span>` : '';
    return `<button type="button" class="notes-tag${active}${extraClass}" data-tag="${escapeHtml(name)}" title="Filtrar por #${escapeHtml(name)}">#${escapeHtml(name)}${n}</button>`;
}

function renderNotesSidebar() {
    const listEl = document.getElementById('notes-list');
    const tagsEl = document.getElementById('notes-tags');
    const footEl = document.getElementById('notes-footer');
    if (!listEl || !tagsEl || !footEl) return;

    const chips = notesState.tags.map(t => notesTagChip(t.name, '', t.count));
    if (notesState.tag && !notesState.tags.some(t => t.name === notesState.tag)) chips.unshift(notesTagChip(notesState.tag));
    tagsEl.innerHTML = chips.join('');
    tagsEl.hidden = chips.length === 0;

    const filtered = !!(notesState.query || notesState.tag);
    if (!notesState.loaded) {
        listEl.innerHTML = '<div class="notes-list-empty">Cargando notas…</div>';
    } else if (notesState.error) {
        listEl.innerHTML = `<div class="notes-list-empty notes-error">${escapeHtml(notesState.error)}</div>`;
    } else if (!notesState.list.length) {
        listEl.innerHTML = filtered
            ? '<div class="notes-list-empty">Ninguna nota coincide con el filtro.</div>'
            : '<div class="notes-list-empty">Todavía no hay notas.</div>';
    } else {
        listEl.innerHTML = notesState.list.map(n => {
            const active = n.id === notesState.selectedId ? ' active' : '';
            const tags = (n.tags || []).map(t => '#' + escapeHtml(t)).join(' ');
            const meta = [tags, escapeHtml(taskDocRelativeTime(n.updated))].filter(Boolean).join(' · ');
            return `<button type="button" class="notes-item${active}" data-note-id="${escapeHtml(n.id)}">
                <span class="notes-item-title">${escapeHtml(n.title)}</span>
                ${n.excerpt ? `<span class="notes-item-excerpt">${escapeHtml(n.excerpt)}</span>` : ''}
                <span class="notes-item-meta">${meta}</span>
            </button>`;
        }).join('');
    }

    const count = notesState.list.length;
    footEl.textContent = notesState.loaded && !notesState.error
        ? `${count} ${count === 1 ? 'nota' : 'notas'}${filtered ? ' (filtradas)' : ''}`
        : '';
    footEl.title = notesState.dir ? `Carpeta: ${notesState.dir}` : '';
}

function renderNoteMain() {
    const titleEl = document.getElementById('notes-current-title');
    const metaEl = document.getElementById('notes-current-meta');
    const actionsEl = document.getElementById('notes-actions');
    const bodyEl = document.getElementById('notes-body');
    if (!titleEl || !bodyEl) return;

    if (notesState.editing) {
        renderNoteEditor(titleEl, metaEl, actionsEl, bodyEl);
        return;
    }
    const n = notesState.note;
    if (!n) {
        titleEl.textContent = '💡 Notas';
        metaEl.textContent = '';
        actionsEl.innerHTML = '';
        bodyEl.innerHTML = `<div class="taskdoc-empty">
            <div class="taskdoc-empty-icon">💡</div>
            <div class="taskdoc-empty-title">Tus tips en un solo lugar</div>
            <p>Guarda aquí comandos, trucos y lecciones que quieras recordar entre proyectos.</p>
            <p>Los agentes también escriben aquí: pídeles <em>«guarda este tip en mis notas de Orbit»</em>
               y usarán <code>save_note</code> o <code>append_note</code>.</p>
            <button type="button" class="btn btn-primary btn-sm" data-notes-action="new">＋ Nueva nota</button>
        </div>`;
        return;
    }
    titleEl.textContent = n.title;
    metaEl.textContent = `Actualizada ${taskDocRelativeTime(n.updated)}`;
    metaEl.title = n.updated ? new Date(n.updated).toLocaleString('es') : '';
    actionsEl.innerHTML = `
        <button type="button" class="btn btn-sm" data-notes-action="copy" title="Copiar el Markdown de la nota">📋 Copiar</button>
        <button type="button" class="btn btn-sm" data-notes-action="edit">✏️ Editar</button>
        <button type="button" class="btn btn-danger btn-sm" data-notes-action="delete" title="Mover a la papelera">🗑️ Borrar</button>`;
    const tags = (n.tags || []).map(t => notesTagChip(t)).join('');
    bodyEl.innerHTML = `
        ${tags ? `<div class="notes-tags-row">${tags}</div>` : ''}
        <div class="taskdoc-markdown notes-markdown">${n.body && n.body.trim() ? taskDocRender(n.body) : '<p class="notes-dim">Nota vacía. Usa ✏️ Editar para escribirla.</p>'}</div>
        <div class="notes-path" title="Archivo de la nota">${escapeHtml(n.path || '')}</div>`;
    // The checkboxes are only shown: editing the note is how they change.
    bodyEl.querySelectorAll('input.taskdoc-check').forEach(i => { i.disabled = true; });
}

function renderNoteEditor(titleEl, metaEl, actionsEl, bodyEl) {
    titleEl.textContent = notesState.isNew ? 'Nueva nota' : 'Editando nota';
    metaEl.textContent = notesState.isNew ? '' : (notesState.note ? notesState.note.title : '');
    actionsEl.innerHTML = `
        <button type="button" class="btn btn-sm btn-ghost" data-notes-action="cancel">Cancelar</button>
        <button type="button" class="btn btn-primary btn-sm" data-notes-action="save">💾 Guardar</button>`;
    bodyEl.innerHTML = `
        <div class="notes-edit-banner" id="notes-edit-banner" hidden>⚠️ Esta nota cambió mientras la editas (quizá un agente le agregó un tip). Al guardar podrás elegir qué versión queda.</div>
        <label class="notes-label" for="notes-edit-title">Título</label>
        <input id="notes-edit-title" class="notes-input notes-title-input" maxlength="200" autocomplete="off" placeholder="p. ej. Antigravity: ahorro de cuota">
        <label class="notes-label" for="notes-edit-tags">Etiquetas</label>
        <input id="notes-edit-tags" class="notes-input" autocomplete="off" placeholder="separadas por coma, p. ej. antigravity, cuota">
        <textarea id="notes-edit-body" class="taskdoc-editor notes-editor" spellcheck="false" placeholder="Escribe en Markdown: viñetas, \`código\`, bloques con \`\`\`…"></textarea>
        <div class="notes-edit-hint">Markdown · <kbd>Ctrl</kbd>+<kbd>S</kbd> guarda · <kbd>Esc</kbd> cancela</div>`;
    const o = notesState.editOriginal || { title: '', tags: '', body: '' };
    document.getElementById('notes-edit-title').value = o.title;
    document.getElementById('notes-edit-tags').value = o.tags;
    document.getElementById('notes-edit-body').value = o.body;
}

// ------------------------------------------
// Actions
// ------------------------------------------

function notesDraft() {
    const val = id => (document.getElementById(id) || {}).value || '';
    return { title: val('notes-edit-title'), tags: val('notes-edit-tags'), body: val('notes-edit-body') };
}

function notesDraftDirty() {
    if (!notesState.editing || !notesState.editOriginal) return false;
    const d = notesDraft(), o = notesState.editOriginal;
    return d.title !== o.title || d.tags !== o.tags || d.body !== o.body;
}

// notesLeaveEdit asks before dropping unsaved changes; true means the editor can close.
async function notesLeaveEdit() {
    if (!notesDraftDirty()) return true;
    return appConfirm('Tienes cambios sin guardar en la nota. ¿Los descartas?',
        'Cambios sin guardar', 'Descartar cambios', 'Seguir editando', true, '📝');
}

function notesEndEdit() {
    notesState.editing = false;
    notesState.isNew = false;
    notesState.editBaseHash = '';
    notesState.editOriginal = null;
}

function notesFocusEditor(fieldId) {
    const el = document.getElementById(fieldId);
    if (!el) return;
    el.focus();
    if (el.tagName === 'TEXTAREA') {
        el.setSelectionRange(el.value.length, el.value.length);
        el.scrollTop = el.scrollHeight;
    }
}

async function selectNote(id) {
    if (notesState.editing) {
        if (!notesState.isNew && id === notesState.selectedId) return;
        if (!(await notesLeaveEdit())) return;
        notesEndEdit();
    }
    notesState.selectedId = id;
    renderNotesSidebar();
    await loadSelectedNote();
}

async function startNewNote() {
    if (notesState.editing && !(await notesLeaveEdit())) return;
    notesState.editing = true;
    notesState.isNew = true;
    notesState.editBaseHash = '';
    notesState.editOriginal = { title: '', tags: notesState.tag || '', body: '' };
    renderNoteMain();
    notesFocusEditor('notes-edit-title');
}

function startNoteEdit() {
    const n = notesState.note;
    if (!n) return;
    notesState.editing = true;
    notesState.isNew = false;
    notesState.editBaseHash = n.hash;
    notesState.editOriginal = { title: n.title, tags: (n.tags || []).join(', '), body: n.body || '' };
    renderNoteMain();
    notesFocusEditor('notes-edit-body');
}

async function cancelNoteEdit() {
    if (!(await notesLeaveEdit())) return;
    notesEndEdit();
    renderNoteMain();
    loadSelectedNote(); // loads were paused while editing
}

async function saveNoteEdit() {
    if (!notesState.editing || notesState.saving) return;
    const d = notesDraft();
    const title = d.title.trim();
    if (!title) {
        showToast('La nota necesita un título.');
        notesFocusEditor('notes-edit-title');
        return;
    }
    const payload = { title, body: d.body, tags: d.tags.split(',').map(t => t.trim()).filter(Boolean) };
    notesState.saving = true;
    let r;
    try {
        r = notesState.isNew
            ? await notesRequest('/api/notes', 'POST', payload)
            : await notesRequest(notesNotePath(notesState.selectedId), 'PUT', Object.assign({ baseHash: notesState.editBaseHash }, payload));
    } catch (e) {
        appAlert('Orbit no responde: no se guardó.', 'No se pudo guardar la nota', '❌');
        return;
    } finally {
        notesState.saving = false;
    }

    if (r.status === 409 && r.data.note) {
        const overwrite = await appConfirm(
            'La nota cambió desde que empezaste a editar (un agente le agregó algo u otra ventana la guardó). ' +
            '¿Guardas tu versión encima o descartas tus cambios y ves la versión actual?',
            'La nota cambió', 'Guardar mi versión', 'Descartar mis cambios', true, '⚠️');
        if (overwrite) {
            notesState.editBaseHash = r.data.note.hash;
            return saveNoteEdit();
        }
        notesEndEdit();
        notesState.note = r.data.note;
        renderNoteMain();
        refreshNotesList();
        return;
    }
    if (!r.ok) {
        appAlert(r.data.error || `HTTP ${r.status}`, 'No se pudo guardar la nota', '❌');
        return;
    }
    notesEndEdit();
    notesState.note = r.data.note;
    notesState.selectedId = r.data.note.id;
    renderNoteMain();
    await refreshNotesList();
    showToast('💡 Nota guardada');
}

async function deleteCurrentNote() {
    const n = notesState.note;
    if (!n) return;
    const ok = await appConfirm(
        `¿Borrar la nota «${n.title}»? Se mueve a la carpeta .papelera de las notas, de donde se puede recuperar a mano.`,
        'Borrar nota', 'Borrar', 'Cancelar', true, '🗑️');
    if (!ok) return;
    try {
        const r = await notesRequest(notesNotePath(n.id), 'DELETE');
        if (!r.ok && r.status !== 404) {
            appAlert(r.data.error || `HTTP ${r.status}`, 'No se pudo borrar la nota', '❌');
            return;
        }
    } catch (e) {
        appAlert('Orbit no responde: no se borró.', 'No se pudo borrar la nota', '❌');
        return;
    }
    notesState.note = null;
    notesState.selectedId = '';
    await refreshNotesList();
    if (notesState.list.length) notesState.selectedId = notesState.list[0].id;
    renderNotesSidebar();
    await loadSelectedNote();
    showToast('🗑️ Nota movida a la papelera');
}

async function copyCurrentNote() {
    const n = notesState.note;
    if (!n) return;
    try {
        await navigator.clipboard.writeText(n.body || '');
        showToast('📋 Markdown copiado');
    } catch (e) {
        showToast('No se pudo copiar al portapapeles.');
    }
}

function onNotesSearch(value) {
    clearTimeout(notesSearchTimer);
    notesSearchTimer = setTimeout(() => {
        notesState.query = String(value || '').trim();
        refreshNotesList();
    }, 200);
}

function toggleNotesTag(tag) {
    notesState.tag = notesState.tag === tag ? '' : tag;
    refreshNotesList();
}

function runNotesAction(action) {
    if (action === 'new') startNewNote();
    else if (action === 'edit') startNoteEdit();
    else if (action === 'cancel') cancelNoteEdit();
    else if (action === 'save') saveNoteEdit();
    else if (action === 'delete') deleteCurrentNote();
    else if (action === 'copy') copyCurrentNote();
    else if (action === 'close') closeNotesOnlyView();
}

// One delegated listener per kind of event for the whole tab, wired once.
function initNotesView() {
    const pane = document.getElementById('tab-pane-notes');
    if (!pane || pane.dataset.wired) return;
    pane.dataset.wired = '1';
    pane.addEventListener('click', (ev) => {
        const item = ev.target.closest('[data-note-id]');
        if (item) { selectNote(item.dataset.noteId); return; }
        const tag = ev.target.closest('[data-tag]');
        if (tag) { toggleNotesTag(tag.dataset.tag); return; }
        const act = ev.target.closest('[data-notes-action]');
        if (act) runNotesAction(act.dataset.notesAction);
    });
    pane.addEventListener('keydown', (ev) => {
        if (!notesState.editing) return;
        if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 's') {
            ev.preventDefault();
            saveNoteEdit();
        } else if (ev.key === 'Escape') {
            ev.preventDefault();
            cancelNoteEdit();
        }
    });
    const search = document.getElementById('notes-search-input');
    if (search) search.addEventListener('input', () => onNotesSearch(search.value));
}
