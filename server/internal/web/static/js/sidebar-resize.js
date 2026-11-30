// ==========================================
// Resizable sidebar: drag handle on its right edge
// ==========================================
// The width lives in the --sidebar-width CSS variable (not an inline width), so the mobile layout's
// `width: 100%` keeps winning. Dragging left past SIDEBAR_COLLAPSE_AT collapses the sidebar with
// the same state as the header toggle (toggleSidebar), which reopens it at the width it had.
// Terminals are re-fitted on every animation frame while dragging and once more at the end.

const SIDEBAR_WIDTH_KEY = 'orbit.sidebar.width';
const SIDEBAR_MIN_WIDTH = 240;
const SIDEBAR_MAX_WIDTH = 640;
const SIDEBAR_MAX_VIEWPORT = 0.5;
const SIDEBAR_COLLAPSE_AT = 160;
const SIDEBAR_KEY_STEP = 16;
const SIDEBAR_MOBILE_QUERY = '(max-width: 768px)'; // responsive.css stacks the sidebar there

let sidebarDrag = null; // { startX, startWidth, width, collapse, frame }

function sidebarMaxWidth() {
    return Math.max(SIDEBAR_MIN_WIDTH, Math.min(SIDEBAR_MAX_WIDTH, Math.floor(window.innerWidth * SIDEBAR_MAX_VIEWPORT)));
}

function clampSidebarWidth(w) {
    return Math.round(Math.min(sidebarMaxWidth(), Math.max(SIDEBAR_MIN_WIDTH, w)));
}

function sidebarResizeDisabled() {
    return window.matchMedia(SIDEBAR_MOBILE_QUERY).matches;
}

function storedSidebarWidth() {
    try {
        const w = parseInt(localStorage.getItem(SIDEBAR_WIDTH_KEY), 10);
        return Number.isFinite(w) && w > 0 ? w : null;
    } catch (e) {
        return null;
    }
}

// The width the sidebar is set to (the CSS variable), not its on-screen width, which lags behind
// while the width transition runs.
function currentSidebarWidth() {
    const v = parseInt(getComputedStyle(document.documentElement).getPropertyValue('--sidebar-width'), 10);
    if (Number.isFinite(v) && v > 0) return v;
    const sidebar = document.querySelector('.sidebar');
    return sidebar ? Math.round(sidebar.getBoundingClientRect().width) : SIDEBAR_MIN_WIDTH;
}

// Applies a width (clamped); persist=true also remembers it.
function applySidebarWidth(w, persist) {
    const width = clampSidebarWidth(w);
    document.documentElement.style.setProperty('--sidebar-width', width + 'px');
    if (persist) {
        try { localStorage.setItem(SIDEBAR_WIDTH_KEY, String(width)); } catch (e) { /* this page only */ }
    }
    updateSidebarResizerAria(width);
    return width;
}

function resetSidebarWidth() {
    document.documentElement.style.removeProperty('--sidebar-width');
    try { localStorage.removeItem(SIDEBAR_WIDTH_KEY); } catch (e) { /* nothing stored */ }
    updateSidebarResizerAria(currentSidebarWidth());
    refitMainArea();
    showToast('Ancho de la barra lateral restablecido');
}

function updateSidebarResizerAria(width) {
    const handle = document.getElementById('sidebar-resizer');
    if (!handle) return;
    handle.setAttribute('aria-valuenow', String(width));
    handle.setAttribute('aria-valuemin', String(SIDEBAR_MIN_WIDTH));
    handle.setAttribute('aria-valuemax', String(sidebarMaxWidth()));
}

// Re-fits what depends on the main area's size: the terminal (or both split panes). The Live
// Preview and the other tabs are fluid.
function refitMainArea() {
    if (typeof isSplitActive !== 'undefined' && isSplitActive) {
        if (typeof updateSplitDimensions === 'function') updateSplitDimensions();
    } else if (typeof activeTab !== 'undefined' && activeTab === 'terminal' && typeof fitActiveTerminal === 'function') {
        fitActiveTerminal();
    }
}

function initSidebarResize() {
    const handle = document.getElementById('sidebar-resizer');
    if (!handle) return;
    const stored = storedSidebarWidth();
    if (stored) applySidebarWidth(stored, false);
    else updateSidebarResizerAria(currentSidebarWidth());

    handle.addEventListener('pointerdown', onSidebarResizeStart);
    handle.addEventListener('dblclick', () => { if (!sidebarResizeDisabled()) resetSidebarWidth(); });
    handle.addEventListener('keydown', onSidebarResizeKey);

    // A smaller window lowers the maximum: shrink the sidebar with it (the stored width is kept).
    let resizeTimer = null;
    window.addEventListener('resize', () => {
        clearTimeout(resizeTimer);
        resizeTimer = setTimeout(() => {
            const w = storedSidebarWidth();
            if (w) applySidebarWidth(w, false);
        }, 120);
    });
}

function onSidebarResizeStart(e) {
    if (e.button !== 0 || sidebarResizeDisabled()) return;
    const sidebar = document.querySelector('.sidebar');
    if (!sidebar || sidebar.classList.contains('collapsed')) return;
    e.preventDefault();
    const startWidth = currentSidebarWidth();
    sidebarDrag = { startX: e.clientX, startWidth, width: startWidth, collapse: false, frame: 0 };
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch (err) { /* window listeners cover it */ }
    sidebar.classList.add('is-resizing');
    document.body.classList.add('is-resizing-sidebar');
    window.addEventListener('pointermove', onSidebarResizeMove);
    window.addEventListener('pointerup', onSidebarResizeEnd);
    window.addEventListener('pointercancel', onSidebarResizeEnd);
}

function onSidebarResizeMove(e) {
    if (!sidebarDrag) return;
    const raw = sidebarDrag.startWidth + (e.clientX - sidebarDrag.startX);
    sidebarDrag.collapse = raw < SIDEBAR_COLLAPSE_AT;
    sidebarDrag.width = raw;
    if (sidebarDrag.frame) return;
    sidebarDrag.frame = requestAnimationFrame(() => {
        if (!sidebarDrag) return;
        sidebarDrag.frame = 0;
        const sidebar = document.querySelector('.sidebar');
        if (sidebar) sidebar.classList.toggle('will-collapse', sidebarDrag.collapse);
        applySidebarWidth(sidebarDrag.width, false);
        refitMainArea();
    });
}

function onSidebarResizeEnd() {
    if (!sidebarDrag) return;
    const drag = sidebarDrag;
    sidebarDrag = null;
    if (drag.frame) cancelAnimationFrame(drag.frame);
    window.removeEventListener('pointermove', onSidebarResizeMove);
    window.removeEventListener('pointerup', onSidebarResizeEnd);
    window.removeEventListener('pointercancel', onSidebarResizeEnd);
    document.body.classList.remove('is-resizing-sidebar');
    const sidebar = document.querySelector('.sidebar');
    if (sidebar) sidebar.classList.remove('is-resizing', 'will-collapse');

    if (drag.collapse) {
        // Collapse with the header toggle's state; reopening shows the width from before the drag.
        applySidebarWidth(drag.startWidth, true);
        if (sidebar && !sidebar.classList.contains('collapsed') && typeof toggleSidebar === 'function') toggleSidebar();
        return;
    }
    applySidebarWidth(drag.width, true);
    refitMainArea();
}

function onSidebarResizeKey(e) {
    if (sidebarResizeDisabled()) return;
    let delta = 0;
    if (e.key === 'ArrowLeft') delta = -SIDEBAR_KEY_STEP;
    else if (e.key === 'ArrowRight') delta = SIDEBAR_KEY_STEP;
    else if (e.key === 'Home') delta = SIDEBAR_MIN_WIDTH - currentSidebarWidth();
    else if (e.key === 'End') delta = sidebarMaxWidth() - currentSidebarWidth();
    else return;
    e.preventDefault();
    applySidebarWidth(currentSidebarWidth() + (e.shiftKey ? delta * 3 : delta), true);
    refitMainArea();
}
