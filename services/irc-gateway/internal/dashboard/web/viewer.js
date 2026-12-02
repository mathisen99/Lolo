"use strict";
const byId = (id) => document.getElementById(id);
const rows = byId("rows"),
  filters = byId("filters");
const sources = new Map();
let generation = 0,
  paused = false,
  timer,
  before = 0,
  retry,
  lastCursor = {},
  pauseCursor = {};
let mode = "requests", focus = null;
const unseenRequests = new Set();
const groups = new Map(),
  eventIDs = new Set(),
  pending = new Map(),
  activeLoads = new Map();
let needsSnapshot = false,
  manualPause = false;
const clock = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});
function params() {
  return new URLSearchParams(new FormData(filters));
}
function cell(tag, text, cls) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (cls) el.className = cls;
  return el;
}
const eventKey = (e) => e.network + ":" + e.id;
const requestKey = (e) => e.network + ":" + e.request_id;
function compare(a, b) {
  return a.time - b.time || a.network.localeCompare(b.network) || a.id - b.id;
}
function rowEvent(row) {
  return {
    time: Number(row.dataset.time),
    network: row.dataset.network,
    id: Number(row.dataset.id),
  };
}
function position(row, first) {
  row.dataset.time = first.time;
  row.dataset.network = first.network;
  row.dataset.id = first.id;
  const next = [...rows.children].find(
    (n) => n !== row && compare(rowEvent(n), first) < 0,
  );
  if (row.nextElementSibling !== (next || null) || !row.isConnected)
    rows.insertBefore(row, next || null);
}
function item(e) {
  const row = document.createElement("details"),
    head = document.createElement("summary");
  row.dataset.id = e.id;
  const summary = cell("span", "", "summary");
  summary.append(cell("span", e.network, "attribution network"));
  if (e.actor || (e.component === "ai" && e.channel)) {
    summary.append(
      cell(
        "span",
        [e.actor, e.channel].filter(Boolean).join(" · "),
        "attribution",
      ),
    );
  }
  summary.append(document.createTextNode(e.summary));
  if (e.component === "ai" || e.name === "game.codex") {
    row.classList.add("ai-event");
    if (e.body && Date.now() - e.time < 86400000) {
      const body = cell("span", e.body, "message-body");
      body.dataset.expires = String(e.time + 86400000);
      summary.append(body);
    }
  }
  if (
    mode === "requests" &&
    e.detail &&
    ["ai.spending", "ai.model_selected"].includes(e.name)
  ) {
    summary.append(cell("span", e.detail, "measurement"));
  }
  if (e.numeric) summary.prepend(cell("code", e.numeric, "numeric"));
  head.append(
    cell("time", clock.format(e.time)),
    cell("span", e.level, "level " + e.level),
    cell("span", e.component, "component"),
    summary,
  );
  row.append(head);
  row.addEventListener("toggle", () => {
    if (!row.open) return;
    row.querySelector("dl")?.remove();
    const dl = document.createElement("dl");
    const fields = {
      Network: e.network,
      UTC: new Date(e.time).toISOString(),
      Event: e.name,
      Run: e.run,
      Asker: e.actor,
      Request: e.request_id,
      Connection: e.connection,
      Direction: e.direction,
      Numeric: e.numeric,
      Channel: e.channel,
      Details: e.detail,
      Duration: e.duration_ms ? e.duration_ms + " ms" : null,
      Outcome: e.outcome,
      "Channel trace":
        !["ai", "games"].includes(e.component) ? retainedText(e) : null,
    };
    for (const [key, value] of Object.entries(fields))
      if (value) {
        dl.append(cell("dt", key), cell("dd", value));
      }
    if (e.request_id && mode === "events") {
      const game = e.component === "games";
      const action = cell("button", game ? "Show this game task" : "Show this request");
      action.type = "button";
      action.onclick = () => {
        filters.reset();
        changeMode(game ? "games" : "requests", {
          network: e.network,
          request: e.request_id,
        });
      };
      const entry = cell("dd", "");
      entry.append(action);
      dl.append(cell("dt", "Activity"), entry);
    }
    if (fields["Channel trace"]) {
      for (const dt of dl.querySelectorAll("dt"))
        if (dt.textContent === "Channel trace") {
          dt.dataset.expires = dt.nextElementSibling.dataset.expires = String(
            e.time + 86400000,
          );
        }
    }
    row.append(dl);
  });
  return row;
}
async function status() {
  const names = Object.keys(lastCursor);
  if (!names.length) return;
  const labels = await Promise.all(
    names.map(async (name) => {
      try {
        const res = await fetch("/api/networks/" + name + "/status");
        if (!res.ok) throw Error();
        const s = await res.json();
        return name + " · gateway " + s.phase + (s.upstream ? " · upstream " + s.upstream + " (" + clock.format(s.upstream_observed_at) + ")" : "") + (s.upstream_signed_on_at ? " · signed on " + new Date(s.upstream_signed_on_at).toLocaleString() : "");
      } catch {
        return name + " · unavailable";
      }
    }),
  );
  byId("gateway").textContent = labels.join("   |   ");
}
const day = 86400000;
const rowLimit = 600;
const terminal = new Set([
  "ai.failure",
  "ai.skipped",
  "ai.cancelled",
  "ai.expired",
  "ai.busy",
]);
function controls() {
  const n = mode === "events" ? pending.size : unseenRequests.size;
  byId("pause").textContent = paused
    ? "Jump to live" + (n ? ` · ${n}${needsSnapshot ? "+" : ""} new` : "")
    : "Pause";
  byId("empty").hidden = rows.childElementCount > 0;
  byId("older").hidden = !before;
}
function keepPlace() {
  if (!paused) {
    pauseCursor = { ...lastCursor };
    paused = true;
    controls();
  }
}
function label(e) {
  if (e.name === "ai.reply") return "Replied";
  if (terminal.has(e.name))
    return e.outcome === "no_reply" ? "Stayed silent" : e.summary;
  return e.summary;
}
function newGroup(e) {
  const row = document.createElement("details");
  row.className = "request";
  row.dataset.request = e.request_id;
  row.dataset.key = requestKey(e);
  const head = document.createElement("summary");
  const when = cell("time", ""),
    person = cell("strong", "", "person"),
    state = cell("span", "", "phase");
  const question = cell("span", "", "question"),
    answer = cell("span", "", "answer");
  head.append(when, person, state, question, answer);
  const timeline = cell("div", "", "timeline");
  row.append(head, timeline);
  const g = {
    row,
    when,
    person,
    state,
    question,
    answer,
    timeline,
    events: new Map(),
    first: e.id,
  };
  row.addEventListener("toggle", () => {
    if (row.open) {
      keepPlace();
      renderTimeline(g);
    } else timeline.replaceChildren();
  });
  groups.set(requestKey(e), g);
  return g;
}
function renderTimeline(g) {
  if (!g.row.open) return;
  const existing = new Set(
    [...g.timeline.children].map((node) => Number(node.dataset.id)),
  );
  for (const e of ordered(g))
    if (!existing.has(e.id)) {
      const line = item(e);
      line.className += " timeline-event";
      const next = [...g.timeline.children].find(
        (n) => Number(n.dataset.id) > e.id,
      );
      g.timeline.insertBefore(line, next || null);
    }
}
function ordered(g) {
  return [...g.events.values()].sort((a, b) => a.id - b.id);
}
function retainedText(e) {
  return e && e.time + day > Date.now() ? e.body || "" : "";
}
function renderGroup(g) {
  const events = ordered(g),
    first = events[0];
  if (mode === "games") {
    renderGame(g, events, first);
    return;
  }
  const ask = events.find((e) => e.name === "ai.question");
  const replies = events.filter((e) => e.name === "ai.reply");
  const latest =
    events.findLast((e) => terminal.has(e.name) || e.name === "ai.reply") ||
    events.findLast(
      (e) => !["ai.spending", "ai.usage", "ai.progress_usage"].includes(e.name),
    ) ||
    first;
  g.first = first.id;
  g.when.textContent = clock.format(first.time);
  g.person.textContent = [first.network, (ask || first).actor, first.channel]
    .filter(Boolean)
    .join(" · ");
  g.question.textContent =
    retainedText(ask) || (ask ? ask.summary : first.summary);
  g.state.textContent = label(latest);
  g.state.className =
    "phase " + (latest.name === "ai.reply" ? "sent" : latest.level);
  g.answer.textContent = replies.map(retainedText).filter(Boolean).join("\n");
  g.answer.hidden = !g.answer.textContent;
  renderTimeline(g);
}
const gameOutcomes = {
  restart: "The gateway restarted during the build.",
  local_effects: "Used synthesized sound effects.",
  scrimshaw: "Used Scrimshaw after Suno failed.",
  local_audio: "Used Scrimshaw and synthesized sound effects.",
};
function renderGame(g, events, first) {
  const phase = events.findLast((e) => e.name !== "game.codex") || first;
  const activity = events.at(-1);
  g.first = first.id;
  g.when.textContent = clock.format(first.time);
  g.person.textContent = [first.network, first.actor, first.channel]
    .filter(Boolean)
    .join(" · ");
  g.question.textContent = "Game task #" + first.request_id.slice("game-".length);
  g.state.textContent = phase.name === "game.queued" ? "Queued" : phase.summary;
  g.state.className = "phase " + (phase.name === "game.done" ? "sent" : phase.level);
  g.answer.textContent = phase.name === "game.failed" ? phase.detail : Object.hasOwn(gameOutcomes, phase.outcome)
    ? gameOutcomes[phase.outcome]
    : activity.name === "game.codex"
      ? retainedText(activity) || activity.summary
      : "";
  if (phase.name === "game.done") {
    const url = retainedText(phase);
    if (/^https:\/\/botbin\.net\/site\/[a-zA-Z0-9]{12}$/.test(url)) {
      if (g.answer.textContent) g.answer.append(" ");
      const play = cell("a", "Play on Botbin", "game-link");
      play.href = url;
      play.target = "_blank";
      play.rel = "noopener noreferrer";
      g.answer.append(play);
    }
  }
  g.answer.hidden = !g.answer.textContent;
  renderTimeline(g);
}
function merge(list) {
  const changed = new Set();
  for (const e of list) {
    if (mode === "events") {
      if (eventIDs.has(eventKey(e))) continue;
      eventIDs.add(eventKey(e));
      position(item(e), e);
    } else if (e.request_id) {
      const g = groups.get(requestKey(e)) || newGroup(e);
      g.events.set(e.id, e);
      changed.add(g);
    }
  }
  for (const g of changed) {
    renderGroup(g);
    position(g.row, g.events.get(g.first));
  }
  controls();
}
function trimLive() {
  while (rows.childElementCount > rowLimit) {
    const node = rows.lastElementChild;
    if (node.open) break;
    const first = rowEvent(node);
    if (mode !== "events") groups.delete(node.dataset.key);
    else eventIDs.delete(eventKey(first));
    node.remove();
    const cursors = before
      ? JSON.parse(before)
      : Object.fromEntries(Object.keys(lastCursor).map((n) => [n, -1]));
    cursors[first.network] = first.id + 1;
    before = JSON.stringify(cursors);
  }
  controls();
}
async function page(query) {
  const res = await fetch("/api/feed/" + mode + "?" + query);
  if (!res.ok) throw Error();
  return res.json();
}
function matches(e, query) {
  if (query.has("network") && e.network !== query.get("network")) return false;
  if (query.has("request") && e.request_id !== query.get("request")) return false;
  for (const key of [
    "level",
    "component",
    "numeric",
    "connection",
    "channel",
  ]) {
    if (
      query.get(key) &&
      query.get(key).toLowerCase() !== (e[key] || "").toLowerCase()
    )
      return false;
  }
  const q = query.get("q")?.toLowerCase();
  return (
    !q ||
    [
      e.summary,
      e.detail,
      e.name,
      e.channel,
      e.numeric,
      e.actor,
      e.request_id,
      retainedText(e),
    ]
      .join(" ")
      .toLowerCase()
      .includes(q)
  );
}
function receive(e, gen, query) {
  if (gen !== generation) return;
  if (paused) {
    if (
      !manualPause &&
      mode !== "events" &&
      groups.get(requestKey(e))?.row.open
    ) {
      merge([e]);
      return;
    }
    if (
      mode !== "events" &&
      e.request_id &&
      !groups.has(requestKey(e)) &&
      matches(e, query) &&
      pending.size < 2000
    )
      unseenRequests.add(requestKey(e));
    if (pending.size < 2000) pending.set(eventKey(e), e);
    else needsSnapshot = true;
    controls();
    return;
  }
  if (
    mode === "events" ||
    groups.has(requestKey(e)) ||
    (["ai.question", "game.queued"].includes(e.name) && matches(e, query))
  ) {
    merge([e]);
    trimLive();
    return;
  }
  if (activeLoads.has(requestKey(e))) {
    activeLoads.get(requestKey(e)).push(e);
    return;
  }
  if (!e.request_id || !matches(e, query)) return;
  const target = new URLSearchParams(query);
  target.set("request", e.request_id);
  target.set("network", e.network);
  // Load the whole exchange when a later tool or reply first matches a filter.
  const during = [e];
  activeLoads.set(requestKey(e), during);
  page(target)
    .then((result) => {
      if (gen !== generation) return;
      result.events.push(...during);
      if (paused) {
        for (const x of result.events) pending.set(eventKey(x), x);
        controls();
      } else {
        merge(result.events);
        trimLive();
      }
    })
    .catch(() => {
      if (gen === generation) scheduleRecovery();
    })
    .finally(() => {
      if (activeLoads.get(requestKey(e)) === during)
        activeLoads.delete(requestKey(e));
    });
}
function currentQuery() {
  const q = params();
  for (const [k, v] of [...q]) if (!v) q.delete(k);
  if (focus)
    for (const [k, v] of Object.entries(focus)) q.set(k, v);
  if (mode === "games")
    for (const k of ["component", "numeric", "connection"]) q.delete(k);
  return q;
}
function scheduleRecovery() {
  closeStreams();
  clearTimeout(retry);
  byId("live").textContent = "Reconnecting";
  retry = setTimeout(() => refresh(true), 1500);
}
async function refresh(recover = false) {
  const gen = ++generation,
    query = currentQuery();
  closeStreams();
  clearTimeout(retry);
  activeLoads.clear();
  const url = new URLSearchParams(query);
  if (mode !== "requests") url.set("view", mode);
  history.replaceState(
    null,
    "",
    location.pathname + (url.size ? "?" + url : ""),
  );
  byId("events-view").setAttribute("aria-pressed", String(mode === "events"));
  byId("games-view").setAttribute("aria-pressed", String(mode === "games"));
  byId("requests-view").setAttribute(
    "aria-pressed",
    String(mode === "requests"),
  );
  byId("columns").hidden = mode !== "events";
  const clearFocus = byId("clear-focus");
  clearFocus.hidden = !focus;
  if (focus) clearFocus.textContent = "Clear " + [focus.network, focus.request].filter(Boolean).join(" · ");
  for (const k of ["component", "numeric", "connection"])
    filters.elements.namedItem(k).closest("label").hidden = mode === "games";
  if (!recover) {
    paused = false;
    manualPause = false;
    pending.clear();
    unseenRequests.clear();
    needsSnapshot = false;
    groups.clear();
    eventIDs.clear();
    rows.replaceChildren();
    before = 0;
    byId("gap").hidden = true;
  }
  controls();
  byId("live").textContent = "Connecting";
  try {
    const result = await page(query);
    if (gen !== generation) return;
    if (recover) {
      const expanded = [...groups.values()]
        .filter((g) => g.row.open)
        .map((g) => g.row.dataset.key);
      const visible = [...rows.children].find(
        (n) => n.getBoundingClientRect().bottom > 60,
      );
      const anchor = visible?.dataset.key,
        y = visible?.getBoundingClientRect().top;
      groups.clear();
      eventIDs.clear();
      rows.replaceChildren();
      pending.clear();
      unseenRequests.clear();
      needsSnapshot = false;
      merge(result.events);
      for (const id of expanded)
        if (groups.has(id)) groups.get(id).row.open = true;
      if (anchor && groups.has(anchor))
        window.scrollBy(
          0,
          groups.get(anchor).row.getBoundingClientRect().top - y,
        );
      if (paused) pauseCursor = { ...result.cursor };
    } else merge(result.events);
    lastCursor = result.cursor;
    before = result.before;
    status();
    byId("empty").textContent =
      {
        requests: "No requests match this view.",
        games: "No game tasks match this view.",
        events: "No events match this view.",
      }[mode];
    controls();
    connectStream(gen, query, result.cursor);
  } catch {
    if (gen === generation) scheduleRecovery();
  }
}
function closeStreams() {
  for (const stream of sources.values()) stream.close();
  sources.clear();
}
function connectStream(gen, query, after) {
  closeStreams();
  const connected = new Set();
  function connectionLabel() {
    if (gen !== generation) return;
    byId("live").textContent =
      connected.size === sources.size
        ? "Live"
        : connected.size
          ? "Live · reconnecting " +
            [...sources.keys()].filter((n) => !connected.has(n)).join(", ")
          : "Reconnecting";
  }
  for (const [network, cursor] of Object.entries(after)) {
    if (query.has("network") && network !== query.get("network")) continue;
    const stream =
      mode === "events"
        ? new URLSearchParams(query)
        : new URLSearchParams({ component: mode === "games" ? "games" : "ai" });
    if (query.has("request")) stream.set("request", query.get("request"));
    stream.set("after", cursor);
    const live = new EventSource(
      "/api/networks/" + network + "/stream?" + stream,
    );
    sources.set(network, live);
    live.onopen = () => {
      connected.add(network);
      connectionLabel();
    };
    live.onerror = () => {
      connected.delete(network);
      connectionLabel();
    };
    live.onmessage = (msg) => {
      if (gen !== generation) return;
      lastCursor[network] = Number(msg.lastEventId);
      receive({ ...JSON.parse(msg.data), network }, gen, query);
    };
    live.addEventListener("cursor", (msg) => {
      if (gen === generation) lastCursor[network] = Number(msg.lastEventId);
    });
    live.addEventListener("gap", () => {
      if (gen !== generation) return;
      byId("gap").textContent =
        network + " stream resumed from retained history.";
      byId("gap").hidden = false;
      scheduleRecovery();
    });
  }
}
function changeMode(value, target = null) {
  mode = value;
  focus = target;
  refresh();
}
byId("requests-view").onclick = () => changeMode("requests");
byId("games-view").onclick = () => changeMode("games");
byId("events-view").onclick = () => changeMode("events");
byId("clear-focus").onclick = () => changeMode(mode);
byId("pause").onclick = () => {
  if (!paused) {
    manualPause = true;
    keepPlace();
    return;
  }
  paused = false;
  manualPause = false;
  const q = currentQuery(),
    gen = generation,
    missed = needsSnapshot;
  needsSnapshot = false;
  for (const e of pending.values()) receive(e, gen, q);
  pending.clear();
  unseenRequests.clear();
  controls();
  window.scrollTo(0, 0);
  if (missed) connectStream(gen, q, pauseCursor);
};
byId("older").onclick = async () => {
  const gen = generation,
    q = currentQuery(),
    b = byId("older");
  keepPlace();
  b.disabled = true;
  q.set("before", before);
  try {
    const r = await page(q);
    if (gen !== generation) return;
    merge(r.events);
    before = r.before;
    controls();
  } catch {
    byId("gap").hidden = false;
    byId("gap").textContent = "Could not load earlier history.";
  } finally {
    b.disabled = false;
  }
};
filters.oninput = () => {
  clearTimeout(timer);
  timer = setTimeout(() => refresh(), 180);
};
filters.onsubmit = (e) => {
  e.preventDefault();
  refresh();
};
window.addEventListener(
  "scroll",
  () => {
    if (window.scrollY > 50) keepPlace();
  },
  { passive: true },
);
const initial = new URLSearchParams(location.search);
for (const name of ["network", "request"]) {
  const value = initial.get(name);
  if (value) (focus ??= {})[name] = value;
}
if (initial.get("view") === "games") mode = "games";
else if (
  initial.get("view") === "events" ||
  (!initial.has("view") &&
    initial.has("component") &&
    initial.get("component") !== "ai")
)
  mode = "events";
for (const [name, value] of initial) {
  const input = filters.elements.namedItem(name);
  if (input && "value" in input) input.value = value;
}
refresh();
status();
setInterval(() => {
  status();
  const now = Date.now();
  for (const node of rows.querySelectorAll("[data-expires]"))
    if (+node.dataset.expires <= now) node.remove();
  for (const g of groups.values()) {
    let expired = false;
    for (const e of g.events.values())
      if (e.body && e.time + day <= now) {
        delete e.body;
        expired = true;
      }
    if (expired) renderGroup(g);
  }
}, 5000);
