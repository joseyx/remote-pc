# Orbit 2.0 design doc

Draft · 2026-12-28

## Summary

Orbit 2.0 changes Orbit from a cockpit you drive into a control tower you supervise. Orbit will know what every agent is doing, what it needs from you, and whether its task is really done.

Orbit 1.x knows that a terminal is running in a bubble, but not what the agent inside it is doing. With several agents working at once in Brif and Aditum, the only way to find the stuck one, the one waiting on a permission prompt, or the one that finished is to open each terminal and read it.

2.0 closes that gap first. Then it lets Orbit start agents and queue their work, within limits you set per workspace.

## Goals and non-goals

Goals:

- See every agent's state at a glance: working, needs you, waiting, stuck, done or offline.
- Know what each agent is working on in one line, and how far it is against its task criteria.
- Answer a permission prompt or a question from one screen or the Android app, without opening the terminal.
- Start a task from Projects or ClickUp in one click, with the agent told what "done" means.
- Let Orbit run a queue of tasks you approved, with limits per workspace.
- Work the same for Antigravity (`agy`, Brif) and Claude Code (`claude`, Aditum).

Non-goals:

- Replacing the team tracker. ClickUp stays the source of truth for tickets, as since 1.11.
- Merging PRs or deploying. Orbit stops at an open PR that a person reviews.
- A cloud service. Orbit stays local-first, reachable over LAN or Tailscale.
- Building its own coding agent. Orbit drives the existing CLIs.

## What 2.0 builds on

Most of the parts exist in v1.15.0. What is missing is the layer that ties them to each agent's live state.

| Part (since) | What it does today | Role in 2.0 |
| --- | --- | --- |
| Workspace bubbles and worktrees | Own branch, folder, dev port and DB schema per task | The unit an agent run lives in |
| Detached PTY host (1.8.0) | Terminals survive Orbit restarts, 2 MB ring buffer each | Source of terminal-output signals |
| Live events `/ws/events` (1.8.3) | Pushes bubble, session and workspace changes to the Cockpit | Carries agent state changes |
| Task sheet `TASK.md` (1.12.0) | Description, criteria checkboxes, notes, ticket and PR links; MCP `get_bubble_task` / `update_bubble_task` | The agent's brief and its progress bar |
| Projects (1.11.0) | Phases, dependencies, "ready to start" tasks, `start_project_task` | The list Orbit takes work from |
| GitHub PR plugin (1.11.0) | PR badge per bubble, status moves on its own | The last steps of the board |
| ClickUp inbox (1.10.0) | Mentions with done tracking | One more item type in the inbox |
| Handoffs, daily note, notes | End-of-day summaries and tips via MCP | Generated from the activity timeline |
| Allowed agents per workspace (1.13.0) | Brif runs `agy`, Aditum runs `claude` | Picks which state detector applies |
| Android app | Remote terminals and Claude Code shortcuts | Push notifications and answering prompts |

A prototype of working/idle detection from terminal output, plus an isometric "Virtual Office" view, was built on v1.8.3 and never merged. It is kept in the git stash "WIP virtual office + session activity state" and can seed phase 1.

## Agent state model

Every agent session has one state that Orbit computes from several signals. Every other 2.0 feature reads this state, so it has to be right before anything else is built.

![Agent states: an agent leaves Working only to ask for you, stall or finish](agent-states.svg)

Every state except Offline puts the bubble in your inbox. Answering, instructing, sending it back from review or new output returns the agent to Working.

Signals, from most to least trusted:

1. **Agent report (MCP).** Orbit's MCP tool `report_status(state, summary)`, with `state` set to `working`, `blocked` or `done`. The agent calls it when it starts, gets blocked and finishes. It carries the meaning: "adding retries to the scraper, 3 of 5 criteria done". Inside an Orbit terminal, Orbit's MCP server asks the agent to call it through the instructions it sends at the start of each session; the run brief will ask too.
   - Claude Code (2.1.358) shows those instructions to the model. In a test, Claude reported `working` and then `done` on a multi-step task, and skipped the report for a one-command task, as the instructions allow.
   - The report goes to the agent's own terminal. Orbit finds it from `ORBIT_SESSION_ID`, which Claude Code passes on to its MCP servers (checked with Claude Code 2.1.358). Without it, the report goes to the only agent terminal of the bubble that the MCP server's folder belongs to, or else to the only one that runs in that folder. When Orbit finds no terminal, it doesn't keep the report, and the tool tells the agent.
   - A report counts only for the turn in which it was made. One from before the turn started, or before `/clear`, is ignored. When the turn ends, `done` shows as Done and `blocked` as Needs you. `working` only adds the summary. A hook error or an open prompt wins over the report. For an agent without hooks, a report counts until its terminal writes output more than 1 minute after it.
   - The summary is one line of at most 280 characters, shown under the card's status line. Reports are kept in memory only: the agent reports again on its next turn.
2. **Agent hooks, where the CLI has them.** Both CLIs report when a turn and each tool call start and end. `orbit setup-hooks claude` adds Orbit's hook to Claude Code's user settings (`~/.claude/settings.json`); `orbit setup-hooks` adds it to Antigravity's global `~/.gemini/config/hooks.json`.
   - **Claude Code** also reports its prompts. PermissionRequest fires as a permission dialog opens, and also for its questions (AskUserQuestion), so Needs you is exact. It reports no answer, only the tool's end, so Orbit reads the answer from the terminal: the dialog stays silent until a key is pressed, and the spinner redraws about every 0.1 s while an approved command runs. Output more than 2.5 s after the prompt therefore means it was answered (measured with Claude Code 2.1.358). An MCP server asking the user for input opens a dialog with no tool, which Claude reports as an `elicitation_dialog` notification. Orbit keeps that the dialog is a question, so the inbox does not show it as a permission. The hook runs in exec form, with no shell, and prints nothing, which Claude reads as no decision.
   - **Antigravity CLI** hooks (SessionStart, PreInvocation, PreToolUse, PostToolUse, Stop) report no permission request. Orbit reads that from the terminal instead: agy's spinner redraws about every 0.1 s while it thinks or runs a command, and at a permission prompt or a question it goes silent with the tool call still pending. A pending tool call over 4 s of silence therefore means Needs you (measured with agy 1.6.5). Orbit starts agy with `--mode auto`, so agy only asks about the calls it doesn't judge safe.
   - agy moves a command that runs past its `WaitMsBeforeAsync` (10 s in the test) to the background and ends its turn with `fullyIdle: false`. Its terminal stays silent until the command finishes. Then agy sends PostToolUse for it and resumes on its own to report the result. Orbit therefore shows such a turn as Working ("tarea en segundo plano"), not Waiting, and Stuck after 15 minutes. A command agy starts as a daemon (`IsDaemon`), such as a dev server, doesn't count: agy ends that turn with `fullyIdle: true` while it keeps running (measured with agy 1.6.5).
3. **Agent transcript, where the CLI writes one.** Claude Code keeps a session log on disk. Eco reads it to tell "turn ended" from "quiet while thinking".
4. **Terminal output, for every agent.** Output in the last few seconds means Working. Quiet, with the last lines matching that agent's prompt pattern, means Needs you. Quiet with no match means Waiting. Patterns are kept per agent (`claude`, `agy`), so a new CLI only needs a new pattern set.

Rules:

- An explicit signal (report or hook) wins over inference from terminal output.
- New terminal output always moves the state back to Working.
- Stuck is computed: Working with no new report or ticked criterion for 15 minutes (configurable), or the same error line three times.

The state lives on the session (`agentState`, `stateSince`, `stateReason`, `agentSummary`; at a prompt also `agentTool` and `agentDialog`, which is `permission` or `question`). It is pushed over `/ws/events` as an `agents` event, and every change is written to the activity timeline.

## Control tower

The control tower becomes Orbit's home screen. It answers "what needs me right now?" before it shows anything else.

**Attention inbox (top of the screen).** One list of everything waiting on you, most urgent first:

1. Permission prompts, with the prompt text and Approve / Deny buttons.
2. Questions from an agent, with its last message and a reply box. The reply is sent to the agent's terminal.
3. Runs that finished, with the done-check result and links to the diff, the PR and the dev server.
4. Stuck agents, with the last terminal lines and Nudge / Interrupt / Open buttons.
5. Failing CI and new PR review comments on bubble branches.
6. ClickUp mentions, from the existing inbox.

**Board (below the inbox).** One card per active bubble, in columns Queued, Working, Needs you, Review, PR open and Done. Each card shows:

- the agent's one-line summary from its last `report_status`;
- progress as ticked `TASK.md` criteria (for example 3/5);
- time in the current state and since the last progress;
- the existing chips for project, dev server, port and PR.

The columns map onto the existing bubble task status, so the sidebar and the board never disagree.

**Android.** The app gets the same inbox and a push notification when an agent moves to Needs you, Stuck or Done. Approving a prompt from the phone is what lets you walk away from the desk while agents work.

- Phase 1 ships the notifications (Settings → Agent alerts). Orbit has no cloud to push through, so a foreground service keeps `/ws/events` open. It refetches the terminal list on each `sessions` hint, and once a minute in case a hint is lost while reconnecting; the minute check also runs while `/ws/events` can't open. Changing the PC in Settings removes the old PC's alerts at once, and turning alerts off removes the alerts on screen. Those settings are written under the lock the watch posts with, so no alert of the old setting gets through, not even for an instant. Opening `/ws/events` times out after 15 seconds, so a PC that takes the connection but never answers gets retried. It uses the `specialUse` type because `dataSync` stops after 6 hours a day on Android 15. A battery-optimization exemption keeps the connection through Doze.
- An alert fires when a terminal enters Needs you, Stuck or Done. It also fires on Waiting, but only on a turn end the hooks report (`hook_turn_ended`), even one that ran entirely between two listings. Without hooks, every pause in the output counts as waiting (`quiet`). Claude Code's `SessionStart` (on startup, resume or `/clear`) leaves its terminal at a fresh prompt, which the daemon reports as `hook_session_start` ("lista para empezar" in the Cockpit). Each kind has its own notification channel, so it can be muted. An alert is removed when its terminal changes state or closes. The states present when the watch starts don't alert. The first listing removes earlier alerts unless their terminal is still in the very event they announced.

**Orbit MCP.** The same actions become MCP tools, so another agent can supervise the bubbles too: `list_attention`, `send_to_bubble`, `answer_bubble`, `interrupt_bubble` and `wait_for_bubble`.

## Launching and queueing agents

2.0 ships levels 1 and 2 everywhere. Level 3 is opt-in per workspace, with Brif first. The levels differ in who starts the agent and who talks to it afterwards.

| Level | Who starts the agent | Who talks to it afterwards | Example |
| --- | --- | --- | --- |
| 1. Watch | You: open a terminal in the bubble and type the prompt | You | You start `agy` on a Brif fix. Orbit pings your phone when it asks for permission and when it finishes. |
| 2. Start on click | Orbit, when you press Start on a ready task | You | You press Start on a ticket. Orbit creates the bubble, writes `TASK.md` from the ticket, opens `agy` and sends the brief. |
| 3. Queue | Orbit, from a list you approved, as slots free up | Orbit for fixed follow-ups, you for the rest | In the morning you approve five tasks with a limit of two at once. When one passes its done-check, Orbit starts the next. |

Each level adds what the one before needs to run without you:

- **Level 1** needs only the state model and the control tower.
- **Level 2** adds the run brief. Projects can already create the bubble for a ready task (1.11.0). Level 2 also writes the brief and sends it to the agent.
- **Level 3** adds the done-check, limits, a permission policy and a stop button.

### Run brief

The first message Orbit sends to the agent, also saved at the top of `TASK.md`:

- the task and its criteria, from the ticket;
- the bubble's branch, port and DB schema, and what not to touch;
- the definition of done: the test command passes, every criterion is ticked, a PR to `develop` is open, and `report_status(done)` is called;
- when to stop and ask instead of guessing.

### Done-check

When the agent reports done, Orbit checks for itself before moving the card to Review. It runs the workspace's test command in the bubble, confirms the branch has commits and is pushed, finds the PR through the GitHub plugin, and reads the criteria in `TASK.md`. If a check fails, the failure goes back to the agent (level 3) or to your inbox (level 2).

### Limits and safety (level 3)

- **How many at once:** a maximum number of running agents per workspace, and a pause when the PC's free RAM drops below a threshold. The system monitor already reads RAM.
- **Fixed follow-ups only:** Orbit sends canned messages such as "tests failed, here is the output" or "the PR has 3 review comments, address them". It never improvises instructions.
- **Permission policy:** an unattended agent stops at every permission prompt, so a queue only works if routine actions are pre-allowed. Editing files in the worktree and running tests are allowed. Pushing to protected branches, deleting outside the worktree and touching production are not. Orbit never answers prompts on its own.
- **Stop button:** "Pause all" stops the queue and interrupts every running agent.

## Activity timeline and handoffs

Each bubble keeps a timeline of what happened in it, so you can catch up in seconds and the end-of-day handoff writes itself.

Events come from parts Orbit already has, plus the new state model:

- state changes and each `report_status` summary;
- commits and pushes on the bubble's branch;
- done-check runs and their results;
- PR opened, reviewed, merged (GitHub plugin);
- `TASK.md` criteria ticked;
- ClickUp comments on the bubble's ticket.

The timeline is stored per bubble as append-only JSON lines under `data/`. It feeds three things:

1. **Catch-up view:** "since you last looked" on each card and in a bubble's own tab.
2. **Generated handoff:** at the end of the day, Orbit drafts the handoff for every bubble that changed. You edit it and save it through the existing `save_daily_handoff`.
3. **Standup:** `get_standup_pending` reads the timeline as well as yesterday's handoffs.

## Eco: what to take and where Orbit goes further

Eco knows agents; Orbit knows the work. 2.0 takes Eco's agent supervision and ties it to the task, environment and delivery layers that only Orbit has.

Eco runs on a Mac and drives Claude Code and Codex agents in bubbles. Five patterns are worth taking:

- **Attention list:** one call returns agents sorted by urgency: waiting on a permission (with the question), finished (with the last message), then working. This becomes Orbit's inbox.
- **States from transcript plus terminal:** working, waiting for input, waiting for permission, idle, offline. Orbit's six states extend these.
- **Talking to a bubble without opening it:** send, answer, interrupt and wait-for tools, and reading the conversation even when the agent is offline. These become Orbit MCP tools.
- **Groups per ticket:** a ticket's implementer bubble and its PR reviewer bubbles sit in one group. Orbit can make this a role inside a task: implementer, reviewer.
- **Watchers:** long-running bubbles that loop, such as a hotfix watcher, a PR review watcher and an agent-quota watcher. Orbit can add a watcher role with its own place on the board.

Eco is also reachable from claude.ai as a remote connector. Orbit's MCP runs only over local stdio today.

| Capability | Eco (as its tools show) | Orbit 2.0 |
| --- | --- | --- |
| Agent states and attention list | Yes | Yes, plus Stuck and Done from a check |
| Drive a bubble without opening it | Yes, MCP | Yes, Cockpit, Android and MCP |
| Task, criteria and progress | Notes per bubble | `TASK.md` criteria as the progress bar |
| "Done" verified | Not in its tools | Done-check: tests, commits, PR, criteria |
| Work queue | Not in its tools | From Projects, following dependencies |
| Environment per bubble | Dev server per folder | Port, DB schema, dev server, services, VPN |
| Day view | Bubble notes and summary | Timeline, generated handoffs, standup, calendar |
| Agents | Claude Code, Codex | Claude Code, Antigravity |
| Platform | macOS | Windows first, with macOS and Linux builds |

## Brif and Aditum

Brif is the pilot, so 2.0 has to work without Claude Code hooks. Aditum gets the most exact states, because Claude Code exposes hooks and a transcript.

**Brif**

- The agent is `agy` only (the 1.13.0 default). States come from agy's hooks, `report_status` and its terminal output.
- Antigravity CLI loads Orbit's MCP server. `orbit setup-mcp` registers it in `~/.gemini/config/mcp_config.json`, the only MCP file agy 1.6.5 reads: it ignores a project's `.agents/mcp_config.json`. Each agy session starts its MCP servers as its own children, with its environment, so `report_status` finds the terminal by `ORBIT_SESSION_ID`.
- Branch prefixes stay `fix/` and `feat/` (1.11.0).
- First workspace with level 3 (queue) turned on.

**Aditum**

- The agent is `claude`. Its hooks report turns, tool calls and permission prompts exactly, so its states are exact from day one.
- Eco already runs Aditum's watchers and PR reviewer bubbles. Orbit should not duplicate them until it has the watcher and reviewer roles.
- Release and hotfix branches need a stricter permission policy than Brif before level 3.

## Phased plan

2.0 ships in four phases. Each phase works on its own and must pass its gate before the next one starts.

![Orbit 2.0 roadmap: four phases, three gates](roadmap.svg)

Phase 1 comes first because every later phase reads the agent states it builds.

The work is tracked on GitHub in the epic [#123](https://github.com/joseyx/remote-pc/issues/123), with one sub-issue per phase and smaller sub-issues inside each. Every PR closes its own sub-issue with `Closes #N`, as the repo's PR checks already require.

| Phase | Version | Issue |
| --- | --- | --- |
| 1. See every agent | 2.0-alpha | [#119](https://github.com/joseyx/remote-pc/issues/119) |
| 2. Answer from one place | 2.0-beta | [#120](https://github.com/joseyx/remote-pc/issues/120) |
| 3. Delegate | 2.0 | [#121](https://github.com/joseyx/remote-pc/issues/121) |
| 4. Catch up | 2.1 | [#122](https://github.com/joseyx/remote-pc/issues/122) |

## Risks and open questions

The biggest risk is a wrong state. An inbox that misses a waiting agent is worse than no inbox.

| Risk | Mitigation |
| --- | --- |
| Prompt patterns break when a CLI changes its screen | Prefer reports and hooks; patterns versioned per agent; a "state looks wrong" button that saves the terminal tail for fixing |
| Agents forget to call `report_status` | The brief asks for it; terminal signals as fallback; Stuck catches silence |
| Unattended agents with wide permissions do damage | Level 3 opt-in; permission policy; worktree isolation; Pause all |
| Too many agents and dev servers for one PC | Per-workspace limit; pause on low free RAM |
| Agent plan quota runs out mid-queue | Daily cap per workspace; a quota watcher, as Eco has |
| 2.0 work restarts the installed Orbit and kills open terminals | Dev builds on port 8089 with their own data folder, as AGENTS.md requires |

Open questions:

- [x] Does Antigravity CLI support MCP servers and hooks? Yes, both: see the signals above and Brif.
- [ ] Where does Antigravity CLI keep its transcript?
- [ ] Which test command defines "done" in each Brif repo?
- [ ] How many agents at once for Brif at level 3?
- [ ] Keep Eco for Aditum's watchers and PR reviews, or move them into Orbit after phase 2?
- [ ] Should Orbit offer its MCP over HTTP (through Tailscale) so Claude on the phone can drive it, as Eco does?
