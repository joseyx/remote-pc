// Agent states (Orbit 2.0): what each agent terminal is doing, shown on the bubble cards and the
// terminal tabs. The daemon computes the state of every agent terminal from its CLI's hooks, its
// output and the agent's own report_status, and serves it with the terminal list (agentState,
// stateSince, stateReason, agentTool, stateDetail, agentSummary); this file only words it. See
// docs/orbit-2.0/README.md#agent-state-model.

// urgency orders the states when a bubble has several agents: the card shows the one that most
// needs you.
const AGENT_STATES = {
    needs_you: { label: 'Te necesita', cls: 'needs-you', urgency: 0 },
    stuck:     { label: 'Trabado',     cls: 'stuck',     urgency: 1 },
    done:      { label: 'Terminó',     cls: 'done',      urgency: 2 },
    waiting:   { label: 'Esperando',   cls: 'waiting',   urgency: 3 },
    working:   { label: 'Trabajando',  cls: 'working',   urgency: 4 },
    offline:   { label: 'Sin agente',  cls: 'offline',   urgency: 5 },
};

const AGENT_TIME_REFRESH_MS = 15000;

function agentStateInfo(state) {
    return AGENT_STATES[state] || null;
}

// What the agent is doing, in a few words, from the signal behind its state.
function agentStateDetail(s) {
    switch (s.stateReason) {
        case 'hook_tool': return s.agentTool ? `usando ${s.agentTool}` : 'usando una herramienta';
        case 'hook_prompt':
            // agy's ask_question and Claude Code's AskUserQuestion are questions, not permissions.
            if (s.agentTool === 'ask_question' || s.agentTool === 'AskUserQuestion') return 'te hizo una pregunta';
            if (s.agentTool === 'ExitPlanMode') return 'quiere que apruebes su plan';
            return s.agentTool ? `pide permiso para ${s.agentTool}` : 'espera tu respuesta';
        case 'hook_running': return 'pensando';
        case 'hook_turn_ended': return 'terminó su turno';
        case 'hook_session_start': return 'lista para empezar';
        case 'hook_background': return 'tarea en segundo plano';
        case 'hook_error': return s.stateDetail ? `error: ${s.stateDetail}` : 'terminó con un error';
        case 'report_done': return 'tarea lista';
        case 'report_blocked': return 'pidió tu ayuda';
        case 'no_progress': return `sin avances hace 15 min${s.agentTool ? ` · ${s.agentTool}` : ''}`;
        case 'output': return 'escribiendo en la terminal';
        case 'quiet': return 'terminal quieta';
        case 'exited': return 'terminal cerrada';
        default: return '';
    }
}

// Compact time since an ISO date: "40 s", "12 min", "3 h", "2 d".
function formatAgentDuration(sinceIso) {
    const since = new Date(sinceIso).getTime();
    if (!since) return '';
    const secs = Math.max(0, Math.floor((Date.now() - since) / 1000));
    if (secs < 60) return `${secs} s`;
    const mins = Math.floor(secs / 60);
    if (mins < 60) return `${mins} min`;
    const hours = Math.floor(mins / 60);
    if (hours < 48) return `${hours} h`;
    return `${Math.floor(hours / 24)} d`;
}

function agentRoleIcon(s) {
    return s.role === 'claude' ? '🤖' : '🚀';
}

// The bubble's agent terminals, most urgent first (ties: the one longest in its state).
function bubbleAgentSessions(b) {
    return getBubbleSessions(b)
        .filter(s => agentStateInfo(s.agentState))
        .sort((x, y) => {
            const ux = agentStateInfo(x.agentState).urgency;
            const uy = agentStateInfo(y.agentState).urgency;
            if (ux !== uy) return ux - uy;
            return new Date(x.stateSince || 0).getTime() - new Date(y.stateSince || 0).getTime();
        });
}

function agentTitleText(s, info, detail) {
    const name = (typeof sessionCustomNames !== 'undefined' && sessionCustomNames[s.id]) || s.name || 'Agente';
    const parts = [`${name}: ${info.label}`];
    if (detail) parts.push(detail);
    if (s.stateSince) parts.push(`desde hace ${formatAgentDuration(s.stateSince)}`);
    if (s.agentSummary) parts.push(`«${s.agentSummary}»`);
    return parts.join(' · ');
}

// The status line of a bubble card: the state of its most urgent agent, what it is doing and for
// how long, plus how many other agents the bubble runs, and below it the agent's own summary from
// report_status. Empty without agent terminals.
function agentStatusLineHtml(b) {
    const agents = bubbleAgentSessions(b);
    if (agents.length === 0) return '';
    const s = agents[0];
    const info = agentStateInfo(s.agentState);
    const detail = agentStateDetail(s);
    const others = agents.length - 1;
    const othersTitle = agents.slice(1).map(o => {
        const oi = agentStateInfo(o.agentState);
        return agentTitleText(o, oi, agentStateDetail(o));
    }).join('\n');
    return `
        <div class="agent-status-line ${info.cls}" title="${escapeHtml(agentTitleText(s, info, detail))}">
            <span class="agent-state-dot ${info.cls}"></span>
            <span class="agent-state-label">${agentRoleIcon(s)} ${info.label}</span>
            ${detail ? `<span class="agent-state-detail">${escapeHtml(detail)}</span>` : ''}
            ${s.stateSince ? `<span class="agent-state-since" data-agent-since="${escapeHtml(s.stateSince)}">${formatAgentDuration(s.stateSince)}</span>` : ''}
            ${others > 0 ? `<span class="agent-state-more" title="${escapeHtml(othersTitle)}">+${others}</span>` : ''}
        </div>
        ${s.agentSummary ? `<div class="agent-summary-line ${info.cls}" title="${escapeHtml(s.agentSummary)}">${escapeHtml(s.agentSummary)}</div>` : ''}
    `;
}

// Extra class for a card whose agent needs you, so it stands out in the list.
function agentCardClass(b) {
    const agents = bubbleAgentSessions(b);
    if (agents.length === 0) return '';
    const st = agents[0].agentState;
    return st === 'needs_you' || st === 'stuck' ? `agent-attention agent-${agentStateInfo(st).cls}` : '';
}

// The state dot of a terminal tab; null for terminals without an agent state, which keep their
// running dot.
function agentStateDotHtml(s) {
    const info = agentStateInfo(s.agentState);
    if (!info) return null;
    return `<span class="agent-state-dot ${info.cls}" title="${escapeHtml(agentTitleText(s, info, agentStateDetail(s)))}"></span>`;
}

// Times tick between refreshes without re-rendering the list.
function refreshAgentTimes() {
    if (document.hidden) return;
    document.querySelectorAll('[data-agent-since]').forEach(el => {
        el.textContent = formatAgentDuration(el.getAttribute('data-agent-since'));
    });
}

setInterval(refreshAgentTimes, AGENT_TIME_REFRESH_MS);
