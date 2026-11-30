// ==========================================
// GitHub PRs per bubble (plugin "github_prs")
// ==========================================
// The daemon looks up with GitHub CLI the PRs whose head branch is each bubble's branch, and pushes
// {"type":"github"} on /ws/events when they change. This file keeps the last report, draws a
// compact badge on each bubble card and in the open bubble's header, and offers a manual refresh.
// Everything that comes from GitHub is set with textContent / title: it is never parsed as HTML.

const GITHUB_PRS_FALLBACK_MS = 5 * 60 * 1000; // in case the live channel is down
const GITHUB_BADGE_MAX = 3;                   // PR numbers shown per badge; the rest go in "+N"
const GITHUB_PR_URL_RE = /^https:\/\/github\.com\//;

let githubPRsReport = { enabled: false, bubbles: {} };
let githubPRsSeq = 0;            // drops responses that arrive after a newer request
let githubRefreshBusy = false;

const GITHUB_STATE_LABEL = {
    open: 'Abierta',
    draft: 'Borrador',
    approved: 'Abierta · aprobada',
    changes: 'Abierta · con cambios pedidos',
    merged: 'Mergeada',
    closed: 'Cerrada sin mergear'
};
const GITHUB_REVIEW_LABEL = {
    APPROVED: 'Aprobada',
    CHANGES_REQUESTED: 'Con cambios pedidos',
    REVIEW_REQUIRED: 'Esperando revisión'
};
// Which PR leads the badge (and gives it its color): what still needs attention first.
const GITHUB_STATE_ORDER = { changes: 0, open: 1, approved: 1, draft: 2, merged: 3, closed: 4 };

function githubAuthHeaders() {
    const token = serverInfo ? serverInfo.authToken : '';
    return token ? { 'Authorization': 'Bearer ' + token } : {};
}

function initGitHubPRs() {
    refreshGitHubPRs();
    setInterval(refreshGitHubPRs, GITHUB_PRS_FALLBACK_MS);
}

// Fetches the stored report (cheap: no call to GitHub) and redraws the badges.
async function refreshGitHubPRs() {
    const seq = ++githubPRsSeq;
    let data;
    try {
        const res = await fetch('/api/github/prs', { headers: githubAuthHeaders() });
        if (!res.ok) return;
        data = await res.json();
    } catch (e) {
        return;
    }
    if (seq !== githubPRsSeq) return;
    applyGitHubPRsReport(data);
}

function applyGitHubPRsReport(data) {
    githubPRsReport = (data && typeof data === 'object') ? data : { enabled: false, bubbles: {} };
    if (!githubPRsReport.bubbles || typeof githubPRsReport.bubbles !== 'object') githubPRsReport.bubbles = {};
    renderBubblePRBadges();
    renderActiveBubblePRBadge();
}

// Asks the daemon to query GitHub now (palette "Revisar PRs de GitHub", plugin switched on).
async function triggerGitHubPRsRefresh() {
    if (githubRefreshBusy) {
        showToast('🔀 Ya se están revisando las PRs…');
        return;
    }
    githubRefreshBusy = true;
    showToast('🔀 Revisando PRs en GitHub…');
    try {
        const res = await fetch('/api/github/prs/refresh', { method: 'POST', headers: githubAuthHeaders() });
        const data = await res.json().catch(() => ({}));
        if (data && data.report) {
            githubPRsSeq++; // this report is newer than any GET still in flight
            applyGitHubPRsReport(data.report);
        }
        if (!res.ok) {
            showToast('⚠️ ' + ((data && data.error) || `No se pudieron revisar las PRs (HTTP ${res.status})`));
            return;
        }
        const r = (data && data.result) || {};
        let msg = `🔀 PRs revisadas: ${r.withPrs || 0} bubble(s) con PRs`;
        const changes = Array.isArray(r.statusChanges) ? r.statusChanges.length : 0;
        if (changes) msg += ` · ${changes} estado(s) actualizado(s)`;
        if (Array.isArray(r.errors) && r.errors.length) msg += ` · ${r.errors.length} repo(s) con error`;
        showToast(msg);
    } catch (e) {
        showToast('⚠️ No se pudo contactar al daemon para revisar las PRs');
    } finally {
        githubRefreshBusy = false;
    }
}

// Called by the plugins panel after the plugin is switched on/off or its settings are saved.
function onGitHubPluginChanged(enabled) {
    if (enabled) triggerGitHubPRsRefresh();
    else refreshGitHubPRs();
}

function githubPRState(pr) {
    if (pr.state === 'MERGED') return 'merged';
    if (pr.state === 'CLOSED') return 'closed';
    if (pr.isDraft) return 'draft';
    if (pr.reviewDecision === 'APPROVED') return 'approved';
    if (pr.reviewDecision === 'CHANGES_REQUESTED') return 'changes';
    return 'open';
}

function githubSortedPRs(prs) {
    return prs
        .map((pr, i) => ({ pr, i, w: GITHUB_STATE_ORDER[githubPRState(pr)] }))
        .sort((a, b) => (a.w - b.w) || (a.i - b.i)) // keeps GitHub's newest-first order inside a group
        .map(x => x.pr);
}

function githubPRTooltip(pr) {
    const state = githubPRState(pr);
    const lines = [`#${pr.number} · ${pr.title || '(sin título)'}`];
    lines.push(`Base: ${pr.baseRef || '?'} · Estado: ${GITHUB_STATE_LABEL[state]}`);
    if (pr.state === 'OPEN') {
        lines.push(`Revisión: ${GITHUB_REVIEW_LABEL[pr.reviewDecision] || 'sin decisión'}`);
    } else if (pr.state === 'MERGED' && pr.mergedAt) {
        const d = new Date(pr.mergedAt);
        if (!isNaN(d)) lines.push(`Mergeada el ${d.toLocaleString('es', { dateStyle: 'short', timeStyle: 'short' })}`);
    }
    if (GITHUB_PR_URL_RE.test(pr.url || '')) lines.push('Clic para abrir en GitHub');
    return lines.join('\n');
}

function openGitHubPR(url) {
    if (!GITHUB_PR_URL_RE.test(url || '')) return;
    window.open(url, '_blank', 'noopener');
}

// Builds "🔀 #78" or "🔀 #40 · #41": each number is a link to its PR. Clicks never reach the card,
// so opening a PR does not select the bubble.
function buildGitHubPRBadge(prs) {
    const list = githubSortedPRs(prs);
    const lead = list[0];
    const wrap = document.createElement('span');
    wrap.className = `badge-gh-pr gh-${githubPRState(lead)}`;

    const icon = document.createElement('span');
    icon.className = 'gh-pr-icon';
    icon.textContent = '🔀';
    wrap.appendChild(icon);

    list.slice(0, GITHUB_BADGE_MAX).forEach((pr, i) => {
        if (i > 0) {
            const sep = document.createElement('span');
            sep.className = 'gh-pr-sep';
            sep.textContent = '·';
            wrap.appendChild(sep);
        }
        const hasUrl = GITHUB_PR_URL_RE.test(pr.url || '');
        const el = document.createElement(hasUrl ? 'a' : 'span');
        el.className = `gh-pr-link gh-${githubPRState(pr)}`;
        el.textContent = `#${pr.number}`;
        el.title = githubPRTooltip(pr);
        if (hasUrl) {
            el.href = pr.url;
            el.target = '_blank';
            el.rel = 'noopener noreferrer';
            el.draggable = false;
        }
        wrap.appendChild(el);
    });

    const rest = list.slice(GITHUB_BADGE_MAX);
    if (rest.length) {
        const more = document.createElement('span');
        more.className = 'gh-pr-more';
        more.textContent = `+${rest.length}`;
        more.title = rest.map(githubPRTooltip).join('\n\n');
        wrap.appendChild(more);
    }

    if (list.length > 1) icon.title = `${list.length} PRs de esta rama`;
    else icon.title = githubPRTooltip(lead);
    wrap.addEventListener('click', (e) => {
        e.stopPropagation();
        if (!e.target.closest('a')) openGitHubPR(lead.url); // icon, separators or "+N": the lead PR
    });
    wrap.addEventListener('dragstart', (e) => { e.preventDefault(); e.stopPropagation(); });
    return wrap;
}

function githubEntryFor(bubble) {
    if (!bubble || !githubPRsReport.enabled) return null;
    const entry = githubPRsReport.bubbles[bubble.id];
    if (!entry || !Array.isArray(entry.prs) || !entry.prs.length) return null;
    // The worktree switched branch since the last poll: those PRs are not its work any more.
    if (entry.branch && bubble.branch && entry.branch !== bubble.branch) return null;
    return entry;
}

// Adds the badge to every rendered bubble card (called after the sidebar is drawn).
function renderBubblePRBadges(root) {
    const scope = root || document.getElementById('bubbles-container');
    if (!scope) return;
    scope.querySelectorAll('.badge-gh-pr').forEach(el => el.remove());
    if (!githubPRsReport.enabled) return;
    allBubbles.forEach(b => {
        const entry = githubEntryFor(b);
        if (!entry) return;
        const card = document.getElementById('bubble-card-' + b.id);
        if (!card || !scope.contains(card)) return;
        const slot = card.querySelector('.bubble-card-meta-right');
        if (slot) slot.insertBefore(buildGitHubPRBadge(entry.prs), slot.firstChild);
    });
}

// Badge next to the status and priority of the open bubble.
function renderActiveBubblePRBadge() {
    let holder = document.getElementById('active-bubble-prs');
    if (!holder) {
        const anchor = document.getElementById('active-bubble-priority');
        if (!anchor) return;
        holder = document.createElement('span');
        holder.id = 'active-bubble-prs';
        holder.className = 'active-bubble-prs';
        anchor.after(holder);
    }
    holder.replaceChildren();
    const entry = githubEntryFor(currentBubble);
    if (!entry) {
        holder.hidden = true;
        return;
    }
    holder.appendChild(buildGitHubPRBadge(entry.prs));
    holder.hidden = false;
}
