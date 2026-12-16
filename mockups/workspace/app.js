import {
  agents,
  initialAutomations,
  initialApprovals,
  initialChats,
  initialRuns,
} from "./data.js";
import { searchMeaning } from "./semantic.js";

const paths = {
  logo: "M8 3 3 8v8l5 5m8-18 5 5v8l-5 5M8 8v8m8-8v8M8 12h8",
  plus: "M12 5v14M5 12h14",
  search: "M21 21l-4.4-4.4M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z",
  chat: "M20 11.5a7.5 7.5 0 0 1-7.5 7.5H4l1.5-3.5a7.5 7.5 0 1 1 14.5-4Z",
  inbox: "M4 13l3-7h10l3 7v5H4v-5Zm0 0h5l1 2h4l1-2h5",
  clock: "M12 7v5l3 2m6-2a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z",
  agents: "M12 3 3 8v8l9 5 9-5V8l-9-5ZM3 8l9 5 9-5m-9 5v8",
  settings: "M4 7h16M4 17h16M8 4v6m8 4v6",
  down: "m7 10 5 5 5-5",
  right: "m10 7 5 5-5 5",
  left: "m14 7-5 5 5 5",
  arrow: "M5 12h14m-6-6 6 6-6 6",
  send: "M12 19V5m-6 6 6-6 6 6",
  mic: "M9 10V6a3 3 0 0 1 6 0v4a3 3 0 0 1-6 0Zm-3 0a6 6 0 0 0 12 0m-6 6v5m-3 0h6",
  stop: "M7 7h10v10H7z",
  layers: "m12 3 9 5-9 5-9-5 9-5Zm-9 9 9 5 9-5M3 16l9 5 9-5",
  film: "M4 5h16v14H4zM8 5v14m8-14v14M4 10h4m-4 4h4m8-4h4m-4 4h4",
  database:
    "M4 7c0-2 3.6-3 8-3s8 1 8 3-3.6 3-8 3-8-1-8-3Zm0 0v10c0 2 3.6 3 8 3s8-1 8-3V7M4 12c0 2 3.6 3 8 3s8-1 8-3",
  spark: "M12 2c0 6 4 10 10 10-6 0-10 4-10 10 0-6-4-10-10-10 6 0 10-4 10-10Z",
  archive: "M5 9v11h14V9M3 4h18v5H3zm6 9h6",
  trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 10v7m4-7v7",
  edit: "m4 16 12-12 4 4L8 20H4v-4Zm10-10 4 4",
  close: "m6 6 12 12M6 18 18 6",
  menu: "M4 6h16M4 12h16M4 18h16",
  check: "m5 12 5 5L19 8",
  sun: "M12 3v2m0 14v2M3 12h2m14 0h2M6 6l1 1m10 10 1 1M6 18l1-1M17 7l1-1m-2 5a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z",
};

function icon(name, size = 18) {
  return `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${paths[name]}"/></svg>`;
}

const preferences = {
  theme: "dark",
  accent: "copper",
  density: "comfortable",
};
const accents = {
  Copper: "copper",
  Teal: "teal",
  Blue: "blue",
  Amber: "amber",
  Pink: "pink",
  Violet: "violet",
};
const systemTheme = matchMedia("(prefers-color-scheme: dark)");
const storageKey = "harness-workspace-preview-v1";
let saved;
try {
  saved = JSON.parse(localStorage.getItem(storageKey));
} catch {
  saved = null;
}

let chats = saved?.chats ?? initialChats;
let pending = (saved?.pending ?? initialApprovals).map((request) =>
  request.id === "restart" ? initialApprovals[0] : request,
);
let automations = saved?.automations ?? initialAutomations;
let runs = initialRuns.map((run) => {
  const previous = saved?.runs?.find((item) => item.id === run.id);
  if (previous) return { ...run, ...previous };
  if (
    run.state === "Waiting" &&
    !pending.some((request) => request.run === run.id)
  ) {
    return {
      ...run,
      state: "Resolved",
      summary: "The approval request has been handled.",
    };
  }
  return run;
});
let appearance = { ...preferences, ...saved?.appearance };
let libraryFilter = "Active";
let runFilter = "All";
const runViews = new Map();
let selected = new Set();
let route = "";
let toastTimer;
let dialogTrigger;
let dictation;
let semanticEnabled = false;
let searchTimer;

const sidebar = document.querySelector("#sidebar");
const topbar = document.querySelector("#topbar");
const content = document.querySelector("#content");
const dialog = document.querySelector("#dialog");
const toast = document.querySelector("#toast");
const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘ K" : "Ctrl K";

function persist() {
  try {
    localStorage.setItem(
      storageKey,
      JSON.stringify({ chats, pending, appearance, automations, runs }),
    );
  } catch {
    // The preview still works in memory when storage is disabled.
  }
}

function applyAppearance() {
  const { theme, accent, density } = appearance;
  document.documentElement.dataset.theme =
    theme === "system" ? (systemTheme.matches ? "dark" : "light") : theme;
  document.documentElement.dataset.accent = accent;
  document.documentElement.dataset.density = density;
}

function escapeHtml(value) {
  return String(value).replace(
    /[&<>"']/g,
    (char) =>
      ({
        "&": "&amp;",
        "<": "&lt;",
        ">": "&gt;",
        '"': "&quot;",
        "'": "&#39;",
      })[char],
  );
}

function agentFor(id) {
  return agents.find((agent) => agent.id === id) ?? agents.at(-1);
}

function agentIcon(agent, size = "normal") {
  return `<span class="agent-icon ${agent.tone} ${size}">${icon(agent.icon, size === "large" ? 27 : 19)}</span>`;
}

function heading(kicker, title, description, actions = "") {
  return `<header class="page-heading"><div><p class="eyebrow">${kicker}</p><h1>${title}</h1>
    ${description ? `<p class="lead">${description}</p>` : ""}</div>${actions}</header>`;
}

function announce(message) {
  toast.textContent = message;
  toast.classList.add("visible");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toast.classList.remove("visible"), 3000);
}

function renderSidebar() {
  const links = [
    ["chats", "chat", "All chats"],
    ["inbox", "inbox", "Inbox"],
    ["automations", "clock", "Automations"],
    ["agents", "agents", "Agents"],
  ];
  const [page] = route.split("/");
  const active = page === "runs" ? "automations" : page;
  sidebar.innerHTML = `
    <div class="brand"><a href="#" class="brand-name"><span class="brand-mark">${icon("logo", 19)}</span>harness</a>
      <button class="icon-button mobile-only" data-action="menu" aria-label="Close navigation">${icon("close")}</button></div>
    <a class="new-chat" href="#">${icon("plus")} New chat</a>
    <button class="nav-link" data-action="search">${icon("search")} Search chats <kbd>${shortcut}</kbd></button>
    <div class="nav-group">
      ${links.map(([href, symbol, label]) => `<a href="#${href}" class="nav-link" ${active === href ? 'aria-current="page"' : ""}>${icon(symbol)} ${label}${href === "inbox" && pending.length ? `<span class="badge" aria-label="${pending.length} waiting">${pending.length}</span>` : ""}</a>`).join("")}
    </div>
    <section class="recents" aria-label="Recent chats">
      <p class="sidebar-label">Recent chats</p>
      ${
        chats
          .filter((chat) => !chat.archived)
          .slice(0, 6)
          .map(
            (chat) =>
              `<a class="recent" href="#chat/${chat.id}" ${route === `chat/${chat.id}` ? 'aria-current="page"' : ""}>${escapeHtml(chat.title)}</a>`,
          )
          .join("") || '<p class="no-recents">No recent chats</p>'
      }
      <a class="recent all-link" href="#chats">View all ${icon("arrow", 13)}</a>
    </section>
    <a class="profile nav-link" href="#settings" ${active === "settings" ? 'aria-current="page"' : ""}><span class="avatar">M</span><span class="profile-name">Mircea <small>Personal workspace</small></span>${icon("settings", 16)}</a>`;
}

function renderTopbar(title, parent) {
  topbar.innerHTML = `<div class="breadcrumbs">
    <button class="icon-button mobile-only" data-action="menu" aria-label="Open navigation" aria-controls="sidebar" aria-expanded="false">${icon("menu")}</button>
    <a href="#">Workspace</a>${icon("right", 12)}
    ${parent ? `<a href="#${parent.href}">${parent.title}</a>${icon("right", 12)}` : ""}
    <span>${title}</span>
    </div><span class="preview-label"><i></i> Mock preview</span>`;
}

function composer(agent, chat) {
  return `<form class="composer" data-form="message" ${chat ? `data-chat="${chat.id}"` : ""}>
    <textarea name="message" aria-label="Message" placeholder="${chat ? `Message ${agent.name}…` : "What are you working on?"}" rows="2" required></textarea>
    <div class="composer-tools">
      ${
        chat
          ? `<span class="composer-agent">${icon(agent.icon, 16)} ${agent.name}</span>`
          : `<label class="agent-picker">${icon("agents", 16)}<select name="agent" aria-label="Choose an agent">
          ${[agents.at(-1), ...agents.slice(0, -1)].map((option) => `<option value="${option.id}" ${option.id === agent.id ? "selected" : ""}>${option.name}</option>`).join("")}
        </select>${icon("down", 13)}</label>`
      }
       <div class="composer-actions">
         <span class="dictation-status" role="status"></span>
         <button class="icon-button mic" aria-label="Start dictation" aria-pressed="false" title="Dictate message" type="button" data-action="dictate">${icon("mic", 19)}</button>
         <button class="send" aria-label="Send message" type="submit">${icon("send")}</button>
       </div>
    </div>
  </form>`;
}

function renderHome(agentId) {
  const agent = agentFor(agentId);
  renderTopbar("New chat");
  content.innerHTML = `<section class="home">
    <div class="home-intro">
      <div class="welcome-mark">${icon("logo", 26)}</div>
      <p class="eyebrow">PERSONAL WORKSPACE</p>
      <h1>${agentId ? `Chat with ${agent.name}` : "Welcome back, Mircea."}</h1>
      <p class="lead">${agentId ? agent.description : "Pick up where you left off, or start with a fresh thought."}</p>
      <div class="home-shortcuts">
        <button class="quiet" data-action="search">${icon("search", 15)} Search conversations</button>
        <a class="quiet" href="#agents">${icon("agents", 15)} Browse agents</a>
      </div>
    </div>
    ${composer(agent)}
  </section>`;
}

function chatRow(chat) {
  const agent = agentFor(chat.agent);
  return `<tr>
    <td class="select-cell"><label class="row-select"><input type="checkbox" data-select="${chat.id}" aria-label="Select ${escapeHtml(chat.title)}" ${selected.has(chat.id) ? "checked" : ""}></label></td>
    <td class="title-cell"><a class="row-title" href="#chat/${chat.id}">${escapeHtml(chat.title)}${chat.archived ? '<span class="tag">Archived</span>' : ""}</a></td>
    <td class="agent-cell"><span class="row-agent"><i class="agent-dot ${agent.tone}"></i>${agent.name}</span></td>
    <td class="date-cell">${chat.date}</td>
  </tr>`;
}

function filteredChats() {
  return chats.filter(
    (chat) =>
      libraryFilter === "All" ||
      chat.archived === (libraryFilter === "Archived"),
  );
}

function renderChats() {
  const list = filteredChats();
  renderTopbar("All chats");
  content.innerHTML = `<div class="page">
    ${heading("CHAT LIBRARY", "All chats", "Find, organize, and revisit your conversations.", `<a class="button primary" href="#">${icon("plus", 17)} New chat</a>`)}
    <div class="toolbar">
      <div class="segments" aria-label="Filter chats">${["Active", "Archived", "All"].map((filter) => `<button data-action="library-filter" data-value="${filter}" aria-pressed="${libraryFilter === filter}">${filter}</button>`).join("")}</div>
      <button class="button" data-action="search">${icon("search", 16)} Search chats <kbd>${shortcut}</kbd></button>
    </div>
    <div id="selection-bar" class="selection-bar"></div>
    <table class="chat-table">
      <thead><tr><th class="select-cell"><input id="select-all" type="checkbox" aria-label="Select all visible chats" ${list.length ? "" : "disabled"}></th>
        <th>Conversation</th><th class="agent-cell">Agent</th><th>Updated</th></tr></thead>
      <tbody>${list.map(chatRow).join("")}</tbody>
    </table>
    ${list.length ? "" : `<p class="empty">No ${libraryFilter === "Archived" ? "archived " : ""}conversations here yet.</p>`}
  </div>`;
  updateSelection();
}

function updateSelection() {
  const list = filteredChats();
  const batch = list.filter((chat) => selected.has(chat.id));
  const box = document.querySelector("#select-all");
  box.checked = list.length > 0 && batch.length === list.length;
  box.indeterminate = batch.length > 0 && !box.checked;
  document.querySelectorAll("[data-select]").forEach((input) => {
    input.checked = selected.has(input.dataset.select);
    input.closest("tr").classList.toggle("selected", input.checked);
  });
  document.querySelector("#selection-bar").innerHTML = batch.length
    ? `<strong>${batch.length} selected</strong><div class="batch-actions">
      <button class="small-button" data-action="rename">${icon("edit", 15)} Rename</button>
      ${batch.some((chat) => !chat.archived) ? `<button class="small-button" data-action="archive">${icon("archive", 15)} Archive</button>` : ""}
      ${batch.some((chat) => chat.archived) ? `<button class="small-button" data-action="restore">${icon("archive", 15)} Restore</button>` : ""}
      <button class="small-button danger" data-action="delete">${icon("trash", 15)} Delete</button>
      </div>`
    : `<span>${list.length} ${list.length === 1 ? "conversation" : "conversations"}</span><span class="selection-hint">Select chats to manage them together</span>`;
}

function renderAgents() {
  renderTopbar("Agents");
  content.innerHTML = `<div class="page">
    ${heading("AGENT DIRECTORY", "Agents", "Meet the specialists you can work with.")}
    <div class="agent-grid">${agents
      .map(
        (agent) => `<article class="agent-card">
      <div class="card-top">${agentIcon(agent)}<span class="tag">${agent.kind}</span></div>
      <h2><a class="agent-card-link" href="#agents/${agent.id}">${agent.name}</a></h2><p>${agent.description}</p>
      <div class="card-foot"><span>${agent.model}</span><a class="button" aria-label="Start chat with ${agent.name}" href="#new/${agent.id}">${icon("plus", 15)} Start chat</a></div>
    </article>`,
      )
      .join("")}</div>
  </div>`;
}

function renderAgent(agent) {
  const history = chats.filter((chat) => chat.agent === agent.id);
  renderTopbar(agent.name, { title: "Agents", href: "agents" });
  content.innerHTML = `<div class="page">
    <a class="back-link" href="#agents">${icon("left", 15)} All agents</a>
    <header class="page-heading agent-heading"><div class="agent-identity">${agentIcon(agent, "large")}<div>
      <p class="eyebrow">${agent.kind}</p><h1>${agent.name}</h1><p class="lead">${agent.description}</p>
    </div></div><a class="button primary" href="#new/${agent.id}">${icon("plus", 17)} Start chat</a></header>
    <div class="agent-detail">
      <section class="detail-block"><h2>System prompt</h2><p class="prompt">${escapeHtml(agent.prompt)}</p></section>
      <section class="detail-block"><h2>Configuration</h2><dl class="config"><dt>Language model</dt><dd>${agent.model}</dd></dl>
        <h3>MCP servers &amp; tools</h3>${
          agent.tools.length
            ? agent.tools
                .map(
                  ({
                    server,
                    names,
                  }) => `<details open><summary>${server} <span>${names.length} tools</span></summary>
          <div class="tool-tags">${names.map((name) => `<code>${name}</code>`).join("")}</div></details>`,
                )
                .join("")
            : '<p class="muted">No MCP tools configured.</p>'
        }
      </section>
    </div>
    <section class="history-section"><div class="section-title"><h2>Your conversations</h2><span class="tag">${history.length}</span></div>
      ${
        history.length
          ? `<div class="history">${history.map((chat) => `<a href="#chat/${chat.id}">${icon("chat", 17)}<strong>${escapeHtml(chat.title)}</strong>${chat.archived ? '<span class="tag">Archived</span>' : ""}<time>${chat.date}</time>${icon("right", 14)}</a>`).join("")}</div>`
          : '<p class="empty">You haven’t chatted with this agent yet.</p>'
      }
    </section>
  </div>`;
}

function renderMessages(messages, agent, messageIndex) {
  return `<div class="transcript">${messages
    .map(({ role, name, text }, index) => {
      if (role === "tool") {
        return `<details class="tool-call"><summary>${icon("right", 14)}<span>Tool call</span><code>${escapeHtml(name)}</code></summary>
        <pre>${escapeHtml(text)}</pre></details>`;
      }
      const speaker = {
        user: '<span class="avatar">M</span> You',
        automation: `<span class="avatar automation-avatar">${icon("clock", 15)}</span> Automation prompt`,
        agent: `${agentIcon(agent)} ${agent.name}`,
      }[role];
      return `<article class="message ${role}${String(index) === messageIndex ? " search-match" : ""}">
      <div class="speaker">${speaker}</div><p>${escapeHtml(text)}</p></article>`;
    })
    .join("")}</div>`;
}

function renderChat(chat, messageIndex) {
  const agent = agentFor(chat.agent);
  const title = escapeHtml(chat.title);
  renderTopbar(title, { title: "All chats", href: "chats" });
  content.innerHTML = `<div class="page conversation">
    <div class="conversation-body" tabindex="0" role="region" aria-label="Conversation messages">
    ${heading(chat.archived ? "ARCHIVED CONVERSATION" : "CONVERSATION", title, "", `<a class="button" href="#agents/${agent.id}">${icon(agent.icon, 17)} ${agent.name}</a>`)}
    ${renderMessages(chat.messages, agent, messageIndex)}</div>
    ${chat.archived ? '<p class="empty">Restore this chat from All chats to continue it.</p>' : composer(agent, chat)}
  </div>`;
  const transcript = content.querySelector(".conversation-body");
  const match = transcript.querySelector(".search-match");
  if (match) match.scrollIntoView({ block: "nearest", behavior: "instant" });
  else transcript.scrollTop = transcript.scrollHeight;
}

function renderRuns(list, empty, base = "runs") {
  return list.length
    ? `<div class="history runs">${list
        .map((run) => {
          const automation = automations.find(
            (item) => item.id === run.automation,
          );
          return `<a href="#${base}/${run.id}"><strong>${escapeHtml(automation.name)}</strong><span class="run-trigger">${run.trigger}</span><time>${run.date}</time>
          <span class="tag state ${run.state.toLowerCase()}">${run.state}</span></a>`;
        })
        .join("")}</div>`
    : `<p class="empty">${empty}</p>`;
}

function formatRunDuration(seconds) {
  const minutes = Math.floor(seconds / 60);
  const remainder = seconds % 60;
  return minutes
    ? `${minutes}m${remainder ? ` ${remainder}s` : ""}`
    : `${remainder}s`;
}

function renderRunOverview(scope = "all") {
  const { days, failedOnly } = runViews.get(scope) ?? {
    days: 7,
    failedOnly: false,
  };
  const scoped = runs.filter(
    (run) => scope === "all" || run.automation === scope,
  );
  const inRange = scoped
    .filter((run) => run.daysAgo < days)
    .sort((a, b) => a.daysAgo - b.daysAgo);
  const finished = inRange.filter(
    (run) => run.state === "Failed" || run.state === "Succeeded",
  );
  const failures = finished.filter((run) => run.state === "Failed");
  const rate = finished.length
    ? `${Math.round((100 * failures.length) / finished.length)}%`
    : "—";
  const durations = finished
    .map((run) => run.activeSeconds)
    .filter(Number.isFinite)
    .sort((a, b) => a - b);
  const median = durations.length
    ? formatRunDuration(
        Math.round(
          (durations[Math.floor((durations.length - 1) / 2)] +
            durations[Math.floor(durations.length / 2)]) /
            2,
        ),
      )
    : "—";
  const waiting = scoped.filter((run) =>
    pending.some((request) => request.run === run.id),
  ).length;
  const base = scope === "all" ? "runs" : `automations/${scope}/runs`;
  const failureMetric = `<span>Failure rate</span><strong>${rate}</strong>
    <small>${finished.length ? `${failures.length} of ${finished.length} finished runs` : "No finished runs"}</small>`;
  const waitingMetric = `<span>Waiting for approval</span><strong>${waiting}</strong><small>Right now · all dates</small>`;
  const list = failedOnly ? failures : inRange;
  return `<section class="run-overview history-section" data-run-overview="${scope}" aria-labelledby="run-overview-title">
    <div class="section-title with-actions">
      <h2 id="run-overview-title">Run metrics</h2>
      <div class="segments" aria-label="Run date range">
        ${[7, 30].map((range) => `<button type="button" data-action="metrics-range" data-value="${range}" aria-pressed="${range === days}">Last ${range} days</button>`).join("")}
      </div>
    </div>
    <div class="run-metrics">
      <div class="metric"><span>Total runs</span><strong>${inRange.length}</strong><small>All statuses</small></div>
      ${
        failures.length
          ? `<button type="button" class="metric metric-action failure-metric" data-action="metrics-failed" aria-pressed="${failedOnly}" aria-label="Filter failed runs: ${rate}, ${failures.length} of ${finished.length} finished">${failureMetric}${icon("arrow", 15)}</button>`
          : `<div class="metric">${failureMetric}</div>`
      }
      <div class="metric"><span>Typical duration</span><strong>${median}</strong>
        <small>${durations.length ? "Median · excludes approval waits" : "No finished runs with timing"}</small></div>
      ${
        waiting
          ? `<a class="metric metric-action waiting-metric" href="#inbox">${waitingMetric}${icon("arrow", 15)}</a>`
          : `<div class="metric">${waitingMetric}</div>`
      }
    </div>
    <div class="section-title with-actions run-list-title">
      <div><h2>${failedOnly ? "Failed runs" : "Runs"}</h2><p class="muted">${list.length} ${list.length === 1 ? "run" : "runs"} in the last ${days} days</p></div>
      ${failedOnly ? `<button type="button" class="button" data-action="metrics-failed">${icon("close", 15)} Clear filter</button>` : ""}
    </div>
    ${renderRuns(list, failedOnly ? "No failed runs in this date range." : "No runs in this date range.", base)}
  </section>`;
}

function renderRunHistory() {
  renderTopbar("Run history", { title: "Automations", href: "automations" });
  content.innerHTML = `<div class="page">
    ${heading("AUTOMATIONS", "Run history", "Review the activity and output of your scheduled and webhook runs.")}
    ${renderRunOverview()}
  </div>`;
}

function renderRunDetails(
  run,
  parent = { href: "runs", title: "Run history" },
) {
  const automation = automations.find((item) => item.id === run.automation);
  const approval = pending.find((request) => request.run === run.id);
  const agent = agentFor(run.agent);
  const automationPath = `automations/${automation.id}`;
  renderTopbar("Run details", parent);
  content.innerHTML = `<div class="page">
    <a class="back-link" href="#${parent.href}">${icon("left", 15)} Back to ${parent.title}</a>
    ${heading(
      "AUTOMATION RUN",
      escapeHtml(automation.name),
      `${run.date} · ${run.trigger} · ${agent.name}${Number.isFinite(run.activeSeconds) ? ` · ${formatRunDuration(run.activeSeconds)} active` : ""}`,
      `<div class="heading-actions">
      ${parent.href === automationPath ? "" : `<a class="button" href="#${automationPath}">View automation ${icon("arrow", 15)}</a>`}
      <button class="button" type="button" data-action="run-transcript">${icon("chat", 16)} View transcript</button></div>`,
    )}
    <section class="detail-block">
      <div class="section-title"><h2>Run summary</h2><span class="tag state ${run.state.toLowerCase()}">${run.state}</span></div>
      <p class="muted">${run.summary}</p>
      ${approval ? `<a class="button run-review" href="#inbox">Review request in Inbox ${icon("arrow", 15)}</a>` : ""}
    </section>
    <section class="history-section"><div class="section-title"><h2>Activity</h2></div>
      <ol class="run-events">${run.events
        .map(
          ([time, title, detail]) => `<li>
        <time>${time}</time><div><h3>${title}</h3><p>${detail}</p></div>
      </li>`,
        )
        .join("")}</ol>
    </section>
    <section class="history-section run-transcript" id="run-transcript" aria-labelledby="run-transcript-title" tabindex="-1">
      <div class="section-title"><h2 id="run-transcript-title">Agent transcript</h2><span class="tag">Read-only</span></div>
      ${renderMessages(run.transcript, agent)}
    </section>
  </div>`;
}

function renderInbox() {
  renderTopbar("Inbox");
  content.innerHTML = `<div class="page">
    ${heading("PERSONAL QUEUE", "Inbox", "Handle requests from your chats and automations.")}
    <section><div class="section-title"><h2>Needs your attention</h2><span class="badge">${pending.length}</span></div>
    ${
      pending.length
        ? `<div class="approval-list">${pending
            .map(
              (request) => `<article class="approval">
      <div class="approval-body"><div class="approval-meta"><span class="tag">${request.source}</span><span>${request.context}</span></div>
        <h3>${request.title}</h3><p>${request.detail}</p></div>
      <div class="approval-actions">
        ${request.run ? `<a class="button" href="#inbox/runs/${request.run}">View run</a>` : chats.some((chat) => chat.id === request.chat) ? `<a class="button" href="#chat/${request.chat}">Open chat</a>` : ""}
        ${
          request.type === "question"
            ? `<button class="button primary" data-action="answer" data-id="${request.id}">Answer</button>`
            : `<button class="button" data-action="reject" data-id="${request.id}">Reject</button>
           <button class="button primary" data-action="approve" data-id="${request.id}">Approve</button>`
        }
      </div></article>`,
            )
            .join("")}</div>`
        : '<p class="empty">You’re caught up. No requests are waiting.</p>'
    }
    </section>
    <section class="history-section"><div class="section-title with-actions"><h2>Recent runs</h2>
      <div class="segments" aria-label="Filter runs">${["All", "Waiting", "Running", "Failed"].map((filter) => `<button data-action="run-filter" data-value="${filter}" aria-pressed="${runFilter === filter}">${filter}</button>`).join("")}</div></div>
      ${renderRuns(
        runs.filter(
          (run) =>
            run.daysAgo < 7 && (runFilter === "All" || run.state === runFilter),
        ),
        `No ${runFilter.toLowerCase()} runs.`,
        "inbox/runs",
      )}</section>
  </div>`;
}

const automationPolicies = {
  "read-only": "Read-only",
  approval: "Approval required",
  "auto-approve": "Auto-approve",
};

function triggerLabel(item) {
  if (item.trigger === "webhook") return item.schedule ?? "Webhook";
  return `${escapeHtml(item.cron)} · ${escapeHtml(item.zone)}`;
}

function renderAutomations() {
  renderTopbar("Automations");
  content.innerHTML = `<div class="page">
    ${heading("SCHEDULES & WEBHOOKS", "Automations", "Configure what runs in the background and when.", `<div class="heading-actions"><a class="button" href="#runs">${icon("clock", 16)} Run history</a><a class="button primary" href="#automations/new">${icon("plus", 17)} New automation</a></div>`)}
    <div class="automation-list">${automations
      .map(
        (item) => `<a class="automation-row" href="#automations/${item.id}">
         ${agentIcon(agentFor(item.agent))}<span><strong>${escapeHtml(item.name)}</strong><small>${triggerLabel(item)} <span aria-hidden="true">·</span> ${agentFor(item.agent).name}</small></span>
         <span class="tag ${item.status === "Active" ? "state succeeded" : ""}">${item.status}</span>${icon("right", 17)}
         </a>`,
      )
      .join("")}</div>
  </div>`;
}

function renderAutomation(item) {
  const name = escapeHtml(item.name);
  const link = `#automations/${item.id}`;
  renderTopbar(name, { title: "Automations", href: "automations" });
  content.innerHTML = `<div class="page">
    <a class="back-link" href="#automations">${icon("left", 15)} All automations</a>
    ${heading("AUTOMATION", name, `${agentFor(item.agent).name} · ${item.status}`, `<a class="button primary" href="${link}/edit">${icon("edit", 17)} Edit automation</a>`)}
    <div class="agent-detail">
      <section class="detail-block"><h2>Prompt template</h2><p class="prompt">${escapeHtml(item.prompt)}</p></section>
      <section class="detail-block"><h2>Configuration</h2>
        <dl class="automation-config">
          <div><dt>Trigger</dt><dd>${item.trigger === "webhook" ? "Webhook" : "Schedule"}</dd></div>
          ${item.trigger === "schedule" ? `<div><dt>Cron expression</dt><dd><code>${escapeHtml(item.cron)}</code></dd></div><div><dt>Time zone</dt><dd>${escapeHtml(item.zone)}</dd></div>` : ""}
          <div><dt>Target</dt><dd><a href="#agents/${item.agent}">${agentFor(item.agent).name}</a></dd></div>
          <div><dt>Approval policy</dt><dd>${automationPolicies[item.policy]}</dd></div>
          <div><dt>Status</dt><dd>${item.status}</dd></div>
        </dl>
        ${item.trigger === "webhook" ? '<p class="muted">This preview doesn’t provision a live webhook URL.</p>' : ""}
      </section>
    </div>
    ${renderRunOverview(item.id)}
  </div>`;
}

function renderAutomationEditor(item) {
  const title = item ? "Edit automation" : "New automation";
  const back = item ? `#automations/${item.id}` : "#automations";
  const schedule = item?.trigger !== "webhook";
  renderTopbar(title, { title: "Automations", href: "automations" });
  content.innerHTML = `<div class="page">
    <a class="back-link" href="${back}">${icon("left", 15)} ${item ? "Automation details" : "All automations"}</a>
    ${heading("AUTOMATION CONFIGURATION", title, "Changes are saved in this preview. No jobs or webhooks will run.")}
    <form class="automation-form detail-block" data-form="automation" ${item ? `data-id="${item.id}"` : ""}>
      <label>Name <input name="name" maxlength="100" required value="${escapeHtml(item?.name ?? "")}" placeholder="e.g. Morning inventory"></label>
      <div class="field-pair">
        <label>Trigger <select name="trigger" ${item ? "disabled" : ""}><option value="schedule" ${schedule ? "selected" : ""}>Schedule</option><option value="webhook" ${schedule ? "" : "selected"}>Webhook</option></select></label>
        <label>Target agent or team <select name="agent" required>
          <option value="">Select a target</option>
          ${agents
            .filter((agent) => agent.id !== "general")
            .map(
              (agent) =>
                `<option value="${agent.id}" ${item?.agent === agent.id ? "selected" : ""}>${agent.name}</option>`,
            )
            .join("")}
        </select></label>
      </div>
      <fieldset class="field-pair schedule-fields" ${schedule ? "" : "hidden disabled"}>
        <label>Cron expression <input name="cron" value="${escapeHtml(item?.cron ?? "0 8 * * *")}" required aria-describedby="cron-hint">
          <small id="cron-hint">Five fields; for example, 0 8 * * * runs daily at 08:00.</small></label>
        <label>Time zone <input name="zone" value="${escapeHtml(item?.zone ?? "UTC")}" required placeholder="UTC"></label>
      </fieldset>
      <label>Prompt template <textarea name="prompt" required rows="5" placeholder="Describe what the agent should do on each run.">${escapeHtml(item?.prompt ?? "")}</textarea></label>
      <div class="field-pair">
        <label>Approval policy <select name="policy">
          ${Object.entries(automationPolicies)
            .map(
              ([value, label]) =>
                `<option value="${value}" ${item?.policy === value ? "selected" : ""}>${label}</option>`,
            )
            .join("")}
        </select></label>
        <label>Status <select name="status"><option>Active</option><option ${item?.status === "Paused" ? "selected" : ""}>Paused</option></select></label>
      </div>
      <div class="dialog-actions"><a class="button" href="${back}">Cancel</a>
        <button class="button primary" type="submit">${item ? "Save changes" : "Create automation"}</button></div>
    </form>
  </div>`;
}

function saveAutomation(form, fields, id) {
  const existing = automations.find((item) => item.id === id);
  const name = fields.get("name").trim();
  const prompt = fields.get("prompt").trim();
  const trigger = existing?.trigger ?? fields.get("trigger");
  const cron = fields.get("cron")?.trim();
  const zone = fields.get("zone")?.trim();
  let validZone = true;
  if (trigger === "schedule") {
    try {
      new Intl.DateTimeFormat("en", { timeZone: zone });
    } catch {
      validZone = false;
    }
  }
  const invalid = [
    [!name, "name", "Enter an automation name."],
    [!prompt, "prompt", "Enter a prompt template."],
    [
      trigger === "schedule" && cron.split(/\s+/).length !== 5,
      "cron",
      "Enter a five-field cron expression.",
    ],
    [
      !validZone,
      "zone",
      "Enter a valid time zone, such as UTC or Europe/Bucharest.",
    ],
  ].find(([failed]) => failed);
  if (invalid) {
    const [, field, message] = invalid;
    form.elements[field].setCustomValidity(message);
    form.elements[field].reportValidity();
    return;
  }
  const item = {
    ...existing,
    id: existing?.id ?? crypto.randomUUID(),
    name,
    prompt,
    trigger,
    cron,
    zone,
    agent: fields.get("agent"),
    policy: fields.get("policy"),
    status: fields.get("status"),
  };
  automations = existing
    ? automations.map((automation) =>
        automation.id === id ? item : automation,
      )
    : [item, ...automations];
  persist();
  location.hash = `automations/${item.id}`;
  announce(existing ? "Automation updated" : "Automation created");
}

function renderSettings() {
  renderTopbar("Appearance");
  const choices = [
    [
      "theme",
      "Theme",
      "Choose a palette or follow your system.",
      { System: "system", Dark: "dark", Light: "light" },
    ],
    [
      "accent",
      "Accent color",
      "Used for primary actions and selection.",
      accents,
    ],
    [
      "density",
      "Density",
      "Adjust spacing in navigation and lists.",
      { Comfortable: "comfortable", Compact: "compact" },
    ],
  ];
  content.innerHTML = `<div class="page">
    ${heading("SETTINGS", "Appearance", "Make your workspace feel like yours.")}
    <div class="setting-list">${choices
      .map(
        ([key, title, description, options]) => `<section class="setting">
      <div><h2>${title}</h2><p>${description}</p></div>
      <div class="${key === "accent" ? "swatches" : "segments"}" aria-label="${title}">
        ${Object.entries(options)
          .map(
            ([label, value]) =>
              `<button data-action="appearance" data-key="${key}" data-value="${value}" aria-pressed="${appearance[key] === value}" ${key === "accent" ? `class="swatch ${value}" aria-label="${label}" title="${label}"><i></i>` : `>${label}`}</button>`,
          )
          .join("")}
      </div></section>`,
      )
      .join("")}</div>
    <section class="appearance-preview"><div class="section-title"><h2>Live preview</h2><span class="tag">Sample</span></div>
      <div class="sample"><div class="sample-nav"><span>${icon("chat", 16)} All chats</span><span>${icon("inbox", 16)} Inbox</span><span>${icon("agents", 16)} Agents</span></div>
      <div class="sample-content"><h3>Good to see you.</h3><p>Changes apply across the workspace.</p><span class="button primary">${icon("plus", 16)} New chat</span></div></div>
    </section>
  </div>`;
}

function render() {
  renderSidebar();
  const [page, id, action, runId] = route.split("/");
  const agent = agents.find((item) => item.id === id);
  const chat = chats.find((item) => item.id === id);
  switch (page) {
    case "chats":
      renderChats();
      break;
    case "agents":
      agent ? renderAgent(agent) : renderAgents();
      break;
    case "chat":
      chat ? renderChat(chat, action) : renderChats();
      break;
    case "runs": {
      const run = runs.find((item) => item.id === id);
      if (run) renderRunDetails(run);
      else renderRunHistory();
      break;
    }
    case "inbox": {
      const run = id === "runs" && runs.find((item) => item.id === action);
      if (run) renderRunDetails(run, { href: "inbox", title: "Inbox" });
      else renderInbox();
      break;
    }
    case "automations": {
      const item = automations.find((automation) => automation.id === id);
      const run =
        item &&
        action === "runs" &&
        runs.find(
          (candidate) =>
            candidate.id === runId && candidate.automation === item.id,
        );
      if (id === "new" || (item && action === "edit"))
        renderAutomationEditor(item);
      else if (run)
        renderRunDetails(run, {
          href: `automations/${item.id}`,
          title: escapeHtml(item.name),
        });
      else if (item) renderAutomation(item);
      else renderAutomations();
      break;
    }
    case "settings":
      renderSettings();
      break;
    case "new":
      renderHome(agent?.id);
      break;
    default:
      renderHome();
  }
}

function navigate() {
  cancelDictation();
  route = location.hash.slice(1);
  selected.clear();
  document.body.classList.remove("menu-open");
  render();
  content.scrollTop = 0;
  const focus = route.startsWith("new/")
    ? content.querySelector(".composer textarea")
    : content;
  focus.focus({ preventScroll: true });
}

function openDialog(markup, kind) {
  dialogTrigger = document.activeElement;
  dialog.className = kind;
  dialog.innerHTML = markup;
  dialog.showModal();
}

function insertDictation(text) {
  const input = content.querySelector(".composer textarea");
  if (!input || !text.trim()) return;
  input.value += `${input.value && !/\s$/.test(input.value) ? " " : ""}${text.trim()}`;
  input.setCustomValidity("");
  input.focus();
}

function showDictationFallback(message) {
  if (dialog.open) {
    announce(message);
    return;
  }
  openDialog(
    `<h2 id="dialog-title">Dictation unavailable</h2><p>${message}</p>
    <div class="dialog-actions"><button class="button" data-action="close" autofocus>Close</button>
    <button class="button primary" data-action="dictation-sample">Insert sample transcript</button></div>`,
    "form-dialog",
  );
}

function setDictationState(button, listening) {
  button.setAttribute("aria-pressed", listening);
  button.setAttribute(
    "aria-label",
    listening ? "Stop dictation" : "Start dictation",
  );
  button.title = listening ? "Stop dictation" : "Dictate message";
  button.innerHTML = icon(listening ? "stop" : "mic", 19);
  button.parentElement.querySelector(".dictation-status").textContent =
    listening ? "Listening…" : "";
}

function cancelDictation() {
  if (!dictation) return;
  const recognition = dictation;
  dictation = null;
  recognition.abort();
}

function startDictation(button) {
  if (dictation) {
    dictation.stop();
    return;
  }
  const SpeechRecognition =
    window.SpeechRecognition ?? window.webkitSpeechRecognition;
  if (!SpeechRecognition) {
    showDictationFallback(
      "This browser doesn’t support speech recognition. You can try the compose flow with a sample transcript.",
    );
    return;
  }
  const recognition = new SpeechRecognition();
  recognition.lang = navigator.language;
  recognition.onresult = (event) => {
    if (dictation !== recognition) return;
    const text = Array.from(event.results)
      .slice(event.resultIndex)
      .filter((result) => result.isFinal)
      .map((result) => result[0].transcript)
      .join(" ");
    insertDictation(text);
  };
  recognition.onend = () => {
    if (dictation !== recognition) return;
    dictation = null;
    setDictationState(button, false);
  };
  recognition.onerror = (event) => {
    if (dictation !== recognition) return;
    dictation = null;
    setDictationState(button, false);
    if (event.error === "no-speech")
      announce("No speech detected. Try dictating again.");
    else
      showDictationFallback(
        "Speech recognition couldn’t start or complete. Check microphone permissions, or try a sample transcript.",
      );
  };
  try {
    recognition.start();
    dictation = recognition;
    setDictationState(button, true);
  } catch {
    showDictationFallback(
      "This browser couldn’t start the microphone. You can try a sample transcript instead.",
    );
  }
}

function searchResult(chat, index = -1) {
  const message = chat.messages[index];
  return `<a class="search-result" href="#chat/${chat.id}${message ? `/${index}` : ""}">${icon("chat", 18)}<div>
    <strong>${escapeHtml(chat.title)}</strong><small>${agentFor(chat.agent).name}${message ? ` · ${escapeHtml(message.text)}` : ""}</small>
    </div>${chat.archived ? '<span class="tag">Archived</span>' : ""}${icon("right", 15)}</a>`;
}

function searchResults(query) {
  clearTimeout(searchTimer);
  const target = document.querySelector("#search-results");
  const input = dialog.querySelector("#query");
  const terms = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
  const results = terms.length
    ? chats.filter((chat) => {
        const haystack = [
          chat.title,
          agentFor(chat.agent).name,
          ...chat.messages.map((message) => message.text),
        ]
          .join(" ")
          .toLowerCase();
        return terms.every((term) => haystack.includes(term));
      })
    : chats.filter((chat) => !chat.archived).slice(0, 6);
  target.innerHTML = `<p class="eyebrow" role="status">${terms.length ? `${results.length} KEYWORD ${results.length === 1 ? "MATCH" : "MATCHES"}` : "RECENT CHATS"}</p>
    ${
      results
        .map((chat) => {
          const index = chat.messages.findIndex(
            (message) =>
              terms.length &&
              terms.every((term) => message.text.toLowerCase().includes(term)),
          );
          return searchResult(chat, index);
        })
        .join("") || '<p class="empty">No keyword matches.</p>'
    }`;
  if (!semanticEnabled || !terms.length) return;
  const related = document.createElement("section");
  related.className = "related-results";
  related.setAttribute("aria-label", "Semantic results");
  related.innerHTML =
    '<p class="eyebrow" role="status">Finding related messages…</p>';
  target.append(related);
  const isCurrent = () =>
    dialog.open &&
    related.isConnected &&
    query === input.value &&
    semanticEnabled;
  searchTimer = setTimeout(async () => {
    try {
      const literal = new Set(results.map((chat) => chat.id));
      const matches = await searchMeaning(
        query,
        chats.filter((chat) => !literal.has(chat.id)),
        isCurrent,
      );
      if (!isCurrent()) return;
      related.innerHTML = `<p class="eyebrow" role="status">RELATED BY MEANING · ${matches.length}</p>
        ${matches.map(({ chat, index }) => searchResult(chat, index)).join("") || '<p class="empty">No close matches by meaning.</p>'}`;
    } catch {
      if (isCurrent())
        related.innerHTML =
          '<p class="empty" role="status">The search model couldn’t load or run. Keyword search is still available.</p>';
    }
  }, 250);
}

function openSearch() {
  if (dialog.open) return;
  openDialog(
    `<h2 id="dialog-title" class="visually-hidden">Search chats</h2><div class="search-input">${icon("search", 22)}
    <input id="query" type="search" aria-label="Search chats" placeholder="Search titles, messages, or agents…" autocomplete="off" autofocus>
    <button class="icon-button" data-action="close" aria-label="Close search">${icon("close")}</button></div>
    <div class="search-mode"><button class="small-button" aria-pressed="${semanticEnabled}" data-action="semantic">${icon("spark", 15)} Search by meaning</button>
      <span>About 25 MB on first use. Chat text and searches stay in this browser.</span></div>
    <div id="search-results"></div><footer class="search-footer"><span>Search includes archived chats</span><span><kbd>↵</kbd> Open &nbsp; <kbd>Esc</kbd> Close</span></footer>`,
    "search-dialog",
  );
  searchResults("");
}

function openBatch(action) {
  const list = filteredChats().filter((chat) => selected.has(chat.id));
  if (!list.length) return;
  const rename = action === "rename";
  const label = `${list.length} ${list.length === 1 ? "chat" : "chats"}`;
  openDialog(
    `<form data-form="${action}"><h2 id="dialog-title">${rename ? "Rename" : "Delete"} ${label}?</h2>
    ${
      rename
        ? `<p>Set a new title for each selected conversation.</p><div class="rename-fields">${list
            .map(
              (chat, index) => `<label>${escapeHtml(chat.title)}
      <input name="${chat.id}" value="${escapeHtml(chat.title)}" maxlength="120" required ${index === 0 ? "autofocus" : ""}></label>`,
            )
            .join("")}</div>`
        : `<p>These conversations will be permanently removed from this mock workspace.</p>`
    }
    <div class="dialog-actions"><button type="button" class="button" data-action="close" ${rename ? "" : "autofocus"}>Cancel</button>
      <button class="button ${rename ? "primary" : "destructive"}" type="submit">${rename ? "Save titles" : "Delete chats"}</button></div></form>`,
    "form-dialog",
  );
}

function openAnswer(request) {
  if (!request) return;
  openDialog(
    `<form data-form="answer" data-id="${request.id}"><h2 id="dialog-title">${request.title}</h2>
    <p>${request.detail}</p><label class="answer-label">Your answer<textarea name="answer" required autofocus rows="3"></textarea></label>
    <div class="dialog-actions"><button type="button" class="button" data-action="close">Cancel</button>
    <button class="button primary" type="submit">Send answer</button></div></form>`,
    "form-dialog",
  );
}

function settleApproval(id, message, state) {
  const runId = pending.find((request) => request.id === id)?.run;
  if (runId) {
    runs = runs.map((run) =>
      run.id === runId
        ? {
            ...run,
            state,
            summary:
              state === "Resumed"
                ? "The approval was granted. The run can continue."
                : "The approval was rejected. The collector was not restarted.",
            events: [
              ...run.events,
              ["Now", message, "Recorded in the preview Inbox."],
            ],
          }
        : run,
    );
  }
  pending = pending.filter((request) => request.id !== id);
  persist();
  render();
  announce(message);
}

function archiveSelection(archived) {
  let count = 0;
  chats = chats.map((chat) => {
    if (!selected.has(chat.id) || chat.archived === archived) return chat;
    count++;
    return { ...chat, archived };
  });
  selected.clear();
  persist();
  render();
  announce(
    `${count} ${count === 1 ? "chat" : "chats"} ${archived ? "archived" : "restored"}`,
  );
}

document.addEventListener("click", (event) => {
  const link = event.target.closest("a[href^='#']");
  if (link) {
    if (dialog.open) dialog.close();
    document.body.classList.remove("menu-open");
    topbar
      .querySelector("[data-action='menu']")
      ?.setAttribute("aria-expanded", "false");
    return;
  }
  const button = event.target.closest("[data-action]");
  if (!button) return;
  const { action, value, key, id } = button.dataset;
  switch (action) {
    case "metrics-range":
    case "metrics-failed": {
      const overview = button.closest("[data-run-overview]");
      const scope = overview.dataset.runOverview;
      const view = runViews.get(scope) ?? { days: 7, failedOnly: false };
      if (action === "metrics-range") view.days = Number(value);
      else view.failedOnly = !view.failedOnly;
      runViews.set(scope, view);
      overview.outerHTML = renderRunOverview(scope);
      const updated = content.querySelector("[data-run-overview]");
      const focus =
        (action === "metrics-failed" &&
          updated.querySelector(".failure-metric")) ||
        updated.querySelector(
          '[data-action="metrics-range"][aria-pressed="true"]',
        );
      focus.focus({ preventScroll: true });
      break;
    }
    case "run-transcript": {
      const transcript = document.querySelector("#run-transcript");
      transcript.focus({ preventScroll: true });
      transcript.scrollIntoView({ block: "start" });
      break;
    }
    case "semantic":
      semanticEnabled = !semanticEnabled;
      button.setAttribute("aria-pressed", semanticEnabled);
      searchResults(dialog.querySelector("#query").value);
      break;
    case "dictate":
      startDictation(button);
      break;
    case "dictation-sample":
      dialog.close();
      queueMicrotask(() =>
        insertDictation("What changed overnight in the homelab?"),
      );
      break;
    case "search":
      openSearch();
      break;
    case "close":
      dialog.close();
      break;
    case "menu": {
      const open = document.body.classList.toggle("menu-open");
      topbar
        .querySelector("[data-action='menu']")
        .setAttribute("aria-expanded", open);
      (open ? sidebar : topbar).querySelector("[data-action='menu']").focus();
      break;
    }
    case "library-filter":
      libraryFilter = value;
      selected.clear();
      renderChats();
      content
        .querySelector('[data-action="library-filter"][aria-pressed="true"]')
        .focus();
      break;
    case "run-filter":
      runFilter = value;
      renderInbox();
      content
        .querySelector('[data-action="run-filter"][aria-pressed="true"]')
        .focus();
      break;
    case "archive":
      archiveSelection(true);
      break;
    case "restore":
      archiveSelection(false);
      break;
    case "rename":
    case "delete":
      openBatch(action);
      break;
    case "approve":
      settleApproval(id, "Request approved", "Resumed");
      break;
    case "reject":
      settleApproval(id, "Request rejected", "Rejected");
      break;
    case "answer":
      openAnswer(pending.find((request) => request.id === id));
      break;
    case "appearance":
      appearance[key] = value;
      applyAppearance();
      persist();
      content.querySelectorAll(`[data-key="${key}"]`).forEach((choice) => {
        choice.setAttribute("aria-pressed", choice === button);
      });
      break;
  }
});

document.addEventListener("change", (event) => {
  const input = event.target;
  if (input.name === "trigger" && input.form?.dataset.form === "automation") {
    const schedule = input.form.querySelector(".schedule-fields");
    schedule.hidden = schedule.disabled = input.value !== "schedule";
    return;
  } else if (input.id === "select-all") {
    selected = new Set(
      input.checked ? filteredChats().map((chat) => chat.id) : [],
    );
  } else if (input.dataset.select) {
    if (input.checked) selected.add(input.dataset.select);
    else selected.delete(input.dataset.select);
  } else {
    return;
  }
  updateSelection();
});

dialog.addEventListener("input", (event) => {
  if (event.target.id === "query") searchResults(event.target.value);
  if (
    event.target.form?.dataset.form === "rename" ||
    event.target.form?.dataset.form === "answer"
  ) {
    event.target.setCustomValidity("");
  }
});
content.addEventListener("input", (event) => {
  if (
    event.target.name === "message" ||
    event.target.form?.dataset.form === "automation"
  ) {
    event.target.setCustomValidity("");
  }
});
dialog.addEventListener("close", () => {
  if (
    dialogTrigger?.isConnected &&
    !content.querySelector(".composer textarea:focus")
  )
    dialogTrigger.focus();
});

document.addEventListener("keydown", (event) => {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
    event.preventDefault();
    if (dialog.open && dialog.classList.contains("search-dialog"))
      dialog.close();
    else openSearch();
  }
  if (
    event.key === "Escape" &&
    !dialog.open &&
    document.body.classList.contains("menu-open")
  ) {
    document.body.classList.remove("menu-open");
    const button = topbar.querySelector("[data-action='menu']");
    button.setAttribute("aria-expanded", "false");
    button.focus();
  }
  if (!dialog.open || !dialog.classList.contains("search-dialog")) return;
  const results = [...dialog.querySelectorAll(".search-result")];
  const index = results.indexOf(document.activeElement);
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    const next = index + (event.key === "ArrowDown" ? 1 : -1);
    if (next < 0 && index === 0) dialog.querySelector("#query").focus();
    else
      results[
        Math.min(next < 0 ? results.length - 1 : next, results.length - 1)
      ]?.focus();
  }
  if (event.key === "Enter" && event.target.id === "query") results[0]?.click();
});

document.addEventListener("submit", (event) => {
  const form = event.target;
  const { form: action, chat: chatId, id } = form.dataset;
  if (!action) return;
  event.preventDefault();
  const fields = new FormData(form);
  if (action === "automation") {
    saveAutomation(form, fields, id);
    return;
  } else if (action === "rename") {
    for (const input of form.querySelectorAll("input")) {
      if (input.value.trim()) continue;
      input.setCustomValidity("Enter a non-empty title.");
      input.reportValidity();
      return;
    }
    chats = chats.map((chat) =>
      fields.has(chat.id)
        ? { ...chat, title: fields.get(chat.id).trim() }
        : chat,
    );
  } else if (action === "delete") {
    chats = chats.filter((chat) => !selected.has(chat.id));
  } else if (action === "answer") {
    const text = fields.get("answer").trim();
    if (!text) {
      form.elements.answer.setCustomValidity("Enter an answer.");
      form.elements.answer.reportValidity();
      return;
    }
    const request = pending.find((item) => item.id === id);
    const chat = chats.find((item) => item.id === request?.chat);
    if (chat) chat.messages.push({ role: "user", text });
    dialog.close();
    settleApproval(id, "Answer sent");
    return;
  } else {
    const text = fields.get("message").trim();
    if (!text) {
      form.elements.message.setCustomValidity("Enter a message.");
      form.elements.message.reportValidity();
      return;
    }
    cancelDictation();
    const existing = chats.find((item) => item.id === chatId);
    const chat = existing ?? {
      id: crypto.randomUUID(),
      title: text.length > 56 ? `${text.slice(0, 53)}…` : text,
      agent: fields.get("agent"),
      archived: false,
      messages: [],
    };
    chat.messages.push(
      { role: "user", text },
      {
        role: "agent",
        text: `This is a mock reply from ${agentFor(chat.agent).name}. Your message is saved in this preview; no model or tools were called.`,
      },
    );
    chat.date = "Today";
    chats = [chat, ...chats.filter((item) => item.id !== chat.id)];
    persist();
    if (existing) {
      render();
      content.querySelector("textarea").focus();
    } else {
      location.hash = `chat/${chat.id}`;
    }
    return;
  }
  selected.clear();
  dialog.close();
  persist();
  render();
  content.focus({ preventScroll: true });
  announce(action === "rename" ? "Chat titles updated" : "Chats deleted");
});

systemTheme.addEventListener("change", applyAppearance);
window.addEventListener("hashchange", navigate);
applyAppearance();
navigate();
