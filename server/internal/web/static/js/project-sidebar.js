// ==========================================
// Projects in the sidebar: chips on bubble cards and the "Proyecto" grouping
// ==========================================
// GET /api/projects returns bubbleLinks (which bubble belongs to which project task) next to the
// summaries, and projects.js hands both here on every refresh (on the "projects" and "bubbles"
// hints), so the sidebar never fetches projects one by one. Cards are rendered by workspaces.js as
// HTML strings: every value goes through escapeHtml and colors through projectSafeColor.

const PROJECT_GROUPS_COLLAPSED_KEY = 'orbit.sidebar.projectGroups.collapsed';
const PROJECT_GROUP_NONE = 'none';

let projectLinksByBubble = new Map();   // bubbleId -> link
let projectSummariesById = new Map();   // projectId -> summary (name, color, totals)
let projectSidebarSnapshot = '';
const projectGroupsCollapsed = new Set(projectGroupsReadCollapsed());

function projectGroupsReadCollapsed() {
    try {
        const raw = JSON.parse(localStorage.getItem(PROJECT_GROUPS_COLLAPSED_KEY) || '[]');
        return Array.isArray(raw) ? raw.filter(x => typeof x === 'string') : [];
    } catch (e) {
        return [];
    }
}

// Called by projects.js with each fresh list. Re-renders the sidebar only when something it shows
// changed, and never in the middle of a drag (the drag end applies it).
function setProjectSidebarData(summaries, links) {
    projectSummariesById = new Map((summaries || []).map(s => [s.id, s]));
    projectLinksByBubble = new Map((links || []).map(l => [l.bubbleId, l]));
    const snapshot = JSON.stringify([
        (summaries || []).map(s => [s.id, s.name, s.shortName, s.color, s.totals]),
        links || []
    ]);
    if (snapshot === projectSidebarSnapshot) return;
    projectSidebarSnapshot = snapshot;
    if (typeof draggedBubbleId !== 'undefined' && draggedBubbleId) {
        sidebarRenderDeferred = true;
        return;
    }
    if (typeof renderBubblesList === 'function') renderBubblesList();
}

function projectStatusText(status) {
    const info = (typeof PROJECT_STATUS !== 'undefined' && PROJECT_STATUS[status]) || null;
    return info ? `${info.icon} ${info.label}` : (status || '');
}

function projectDotHtml(color) {
    return `<span class="pj-dot" style="background:${projectSafeColor(color)}"></span>`;
}

// The project chip of a bubble card, or '' for an independent bubble.
function projectChipHtml(b) {
    const l = projectLinksByBubble.get(b.id);
    if (!l) return '';
    const label = l.phaseName ? `${l.shortName} · ${l.phaseName}` : l.shortName;
    const ticket = l.externalId ? ` (${l.externalId})` : '';
    const tip = `${l.name} · ${l.taskKey}${ticket}: ${l.title} · ${projectStatusText(l.status)}\nClic: abrir en Proyectos`;
    return `
        <div class="bubble-card-project">
            <span class="bubble-project-chip" data-project="${escapeHtml(l.projectId)}" data-task="${escapeHtml(l.taskKey)}"
                  onclick="onBubbleProjectChipClick(event, this)" title="${escapeHtml(tip)}">
                ${projectDotHtml(l.color)}<span class="bubble-project-chip-text">${escapeHtml(label)}</span>
            </span>
        </div>`;
}

// Opens the projects panel on the chip's task without selecting the bubble underneath.
function onBubbleProjectChipClick(e, el) {
    e.stopPropagation();
    e.preventDefault();
    if (typeof openProjectAtTask === 'function') openProjectAtTask(el.dataset.project, el.dataset.task);
}

function projectNaturalCompare(a, b) {
    return String(a || '').localeCompare(String(b || ''), undefined, { numeric: true, sensitivity: 'base' });
}

// Groups the visible bubbles into one collapsible section per project (by name), then
// "Sin proyecto". bubbles come already in the chosen sort order (A-Z, priority, status or manual)
// and every section keeps it. Sections without visible bubbles are not shown.
function renderProjectGroupedHtml(bubbles, renderCard) {
    const groups = new Map();
    const loose = [];
    bubbles.forEach(b => {
        const l = projectLinksByBubble.get(b.id);
        if (l && projectSummariesById.has(l.projectId)) {
            if (!groups.has(l.projectId)) groups.set(l.projectId, []);
            groups.get(l.projectId).push(b);
        } else {
            loose.push(b);
        }
    });

    const projects = [...groups.keys()].map(id => projectSummariesById.get(id))
        .sort((a, b) => projectNaturalCompare(a.name, b.name) || projectNaturalCompare(a.id, b.id));
    let html = '';
    projects.forEach(p => {
        const items = groups.get(p.id);
        const t = p.totals || {};
        const ready = t.ready || 0;
        const meta = `${t.done || 0}/${t.total || 0} · ${ready} ${ready === 1 ? 'lista' : 'listas'}`;
        html += projectGroupHtml('p:' + p.id, projectDotHtml(p.color), p.name, meta, items, renderCard,
            `${p.name}: ${t.done || 0} de ${t.total || 0} tareas hechas, ${ready} lista(s) para empezar`);
    });
    if (loose.length) {
        html += projectGroupHtml(PROJECT_GROUP_NONE, '', `Sin proyecto (${loose.length})`, '', loose, renderCard,
            'Bubbles que no pertenecen a ninguna tarea de proyecto');
    }
    return html;
}

function projectGroupHtml(groupId, dot, name, meta, items, renderCard, tip) {
    const collapsed = projectGroupsCollapsed.has(groupId);
    return `
        <div class="bubble-group ${collapsed ? 'is-collapsed' : ''}">
            <button class="bubble-group-head" data-group="${escapeHtml(groupId)}" onclick="toggleProjectGroup(this.dataset.group)"
                    title="${escapeHtml(tip)}" aria-expanded="${collapsed ? 'false' : 'true'}">
                <span class="bubble-group-caret">▸</span>${dot}
                <span class="bubble-group-name">${escapeHtml(name)}</span>
                ${meta ? `<span class="bubble-group-meta">· ${escapeHtml(meta)}</span>` : ''}
                ${groupId === PROJECT_GROUP_NONE ? '' : `<span class="bubble-group-count" title="Bubbles visibles">${items.length}</span>`}
            </button>
            ${collapsed ? '' : `<div class="bubble-group-body">${items.map(renderCard).join('')}</div>`}
        </div>`;
}

function toggleProjectGroup(groupId) {
    if (!groupId) return;
    if (projectGroupsCollapsed.has(groupId)) projectGroupsCollapsed.delete(groupId);
    else projectGroupsCollapsed.add(groupId);
    try {
        localStorage.setItem(PROJECT_GROUPS_COLLAPSED_KEY, JSON.stringify([...projectGroupsCollapsed]));
    } catch (e) { /* kept for this page */ }
    renderBubblesList();
}
