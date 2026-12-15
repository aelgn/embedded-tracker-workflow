// Web UI for embedded-tracker (et) over its JSON HTTP API.
// Hash routes: #/ (all-projects overview), #/KEY, #/KEY-N, #/KEY/settings, #/KEY-ADR-N.
"use strict";

// Synced with store constants.
const STATUSES = ["open", "in_progress", "review", "done", "closed"];
const ACTIVE_STATUSES = ["open", "in_progress", "review"];
const GLOSSARY_MODES = ["repo", "off"];
const ADR_MODES = ["et", "repo", "off"];
const PROJECT_KINDS = ["normal", "epic"];
const KIND_LABELS = { normal: "normal", epic: "epic (its issues are epics)" };
const ISSUE_KINDS = ["normal", "epic"];
const ADR_STATUSES = ["accepted", "superseded", "deprecated"];
const MODE_LABELS = {
  glossary: { "": "not set yet", repo: "repo (GLOSSARY.md)", off: "off" },
  adrs: { "": "not set yet", et: "et (in the tracker)", repo: "repo (docs/adr/)", off: "off" },
};

const LAYOUTS = ["cards", "list", "stats"];
const SORTS = {
  number: { text: "Number" },
  updated: { text: "Recently updated", field: "updated_at", desc: true },
  newest: { text: "Newest", field: "created_at", desc: true },
  oldest: { text: "Oldest", field: "created_at", desc: false },
};

const $ = (id) => document.getElementById(id);

const state = {
  projects: [],
  project: null, // "" for Overview; null before initial route()
  statuses: new Set(ACTIVE_STATUSES),
  query: "",
  label: "",
  epic: "",
  sort: "number",
  view: "", // "", "issue", "settings", or "adr"
  ref: "",
  issue: null,
  editing: "",
  editLoaded: {},
  adrEditing: "",
  adrLoaded: {},
  adrCurrent: null,
  modal: false,
  adr: "",
  settingsDirty: false,
  settingsLoaded: {},
  sessions: [],
  epics: [],
  children: [],
  childStatuses: new Set(STATUSES),
  hoveredEpic: "",
};

const seqs = { projects: 0, issues: 0, sessions: 0, issue: 0, settings: 0, adr: 0, version: 0 };
const drawn = {
  projects: "",
  issues: "",
  stats: "",
  sessions: "",
  labels: "",
  epicFilter: "",
  newIssueEpics: "",
  issue: "",
  epics: "",
  settings: "",
  adrs: "",
  adr: "",
};

async function api(method, path, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  const data = res.status === 204 ? null : await res.json().catch(() => null);
  if (!res.ok) throw new Error((data && data.error) || `${res.status} ${res.statusText}`);
  return data;
}

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v);
  }
  node.append(...children);
  return node;
}

function changed(view, data) {
  const s = JSON.stringify(data);
  if (drawn[view] === s) return false;
  drawn[view] = s;
  return true;
}

const statusText = (s) => s.replaceAll("_", " ");
const when = (t) => new Date(t).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
const shortWhen = (t) =>
  new Date(t).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
const splitLabels = (s) => s.split(",").map((l) => l.trim()).filter(Boolean);
const isEpicProject = (key) => state.projects.some((p) => p.key === key && p.kind === "epic");

// --- Markdown renderer (DOM-only, XSS-safe) ---

const FENCE = /^\s*(```+|~~~+)/;
const HEADING = /^(#{1,6})\s+(.*?)(?:\s+#+)?\s*$/;
const RULE = /^\s*([-*_])(?:\s*\1){2,}\s*$/;
const QUOTE = /^\s*> ?(.*)$/;
const ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const INDENTED = /^(?: {2,}|\t)\S/;
const INLINE =
  /(`+)([^`]|[^`][\s\S]*?[^`])\1(?!`)|\*\*(?!\s)(.+?)\*\*|__(?!\s)(.+?)__|\*(?![\s*])(.+?)(?<!\s)\*|\b_(?![\s_])(.+?)(?<!\s)_\b|\[([^\]]+)\]\(((?:[^()\s]|\([^()\s]*\))+)\)|(https?:\/\/[^\s<>]*[^\s<>.,;:!?)\]'"])|\b([A-Z][A-Z0-9]{1,9}-(?:ADR-)?\d+)\b/g;

function md(text) {
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  const out = document.createDocumentFragment();
  const startsBlock = (l) => FENCE.test(l) || HEADING.test(l) || RULE.test(l) || QUOTE.test(l) || ITEM.test(l);
  const ordered = (marker) => /\d/.test(marker);
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    let m;
    if (!line.trim()) {
      i++;
    } else if ((m = line.match(FENCE))) {
      const code = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith(m[1]); i++) code.push(lines[i]);
      i++;
      out.append(el("pre", {}, el("code", {}, code.join("\n"))));
    } else if ((m = line.match(HEADING))) {
      out.append(el(`h${Math.min(m[1].length + 2, 5)}`, {}, ...inline(m[2])));
      i++;
    } else if (RULE.test(line)) {
      out.append(el("hr"));
      i++;
    } else if (QUOTE.test(line)) {
      const quoted = [];
      for (; i < lines.length && (m = lines[i].match(QUOTE)); i++) quoted.push(m[1]);
      out.append(el("blockquote", {}, md(quoted.join("\n"))));
    } else if ((m = line.match(ITEM))) {
      const kind = ordered(m[2]);
      const items = [];
      while (i < lines.length) {
        const l = lines[i];
        const im = l.match(ITEM);
        if (im && im[1].length < 2 && ordered(im[2]) === kind) {
          items.push([im[3]]);
        } else if (INDENTED.test(l)) {
          items.at(-1).push(l.replace(/^(?: {1,4}|\t)/, ""));
        } else if (!l.trim()) {
          const next = lines.slice(i + 1).find((n) => n.trim());
          const nm = next && next.match(ITEM);
          if (!next || !(INDENTED.test(next) || (nm && nm[1].length < 2 && ordered(nm[2]) === kind))) break;
          items.at(-1).push("");
        } else if (!startsBlock(l)) {
          items.at(-1).push(l);
        } else {
          break;
        }
        i++;
      }
      const start = parseInt(m[2], 10);
      out.append(
        el(
          kind ? "ol" : "ul",
          kind && start !== 1 ? { start } : {},
          ...items.map((it) => el("li", {}, md(it.join("\n"))))
        )
      );
    } else {
      const para = [];
      for (; i < lines.length && lines[i].trim() && (!para.length || !startsBlock(lines[i])); i++) {
        if (para.length) para.push(el("br"));
        para.push(...inline(lines[i].trim()));
      }
      out.append(el("p", {}, ...para));
    }
  }
  return out;
}

function mdText(text) {
  const frag = md(text);
  for (const n of frag.querySelectorAll("br, p, li, h3, h4, h5, pre, hr")) n.after(" ");
  return frag.textContent.replace(/\s+/g, " ").trim();
}

function inline(s) {
  const out = [];
  let last = 0;
  for (const m of s.matchAll(INLINE)) {
    const [all, ticks, code, b1, b2, e1, e2, text, url, bare, ref] = m;
    out.push(s.slice(last, m.index));
    if (ticks) out.push(el("code", {}, code));
    else if (b1 || b2) out.push(el("strong", {}, ...inline(b1 || b2)));
    else if (e1 || e2) out.push(el("em", {}, ...inline(e1 || e2)));
    else if (text) out.push(link(url, inline(text)));
    else if (bare) out.push(link(bare, [bare]));
    else out.push(el("a", { href: `#/${ref}` }, ref));
    last = m.index + all.length;
  }
  out.push(s.slice(last));
  return out;
}

function link(url, children) {
  if (/^https?:\/\//i.test(url)) return el("a", { href: url, target: "_blank", rel: "noopener" }, ...children);
  if (url.startsWith("#/")) return el("a", { href: url }, ...children);
  return el("span", {}, ...children);
}

// --- Feedback ---

let toastTimer;
function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    t.hidden = true;
  }, 4000);
}

async function guard(fn) {
  try {
    await fn();
  } catch (err) {
    toast(err.message);
  }
}

// --- Routing & Layout ---

function parseHash() {
  const h = decodeURIComponent(location.hash.replace(/^#\/?/, ""));
  const m = h.match(/^([A-Za-z][A-Za-z0-9]{1,9})(?:-(\d+)|-adr-(\d+)|\/(settings))?$/i);
  const r = { project: "", view: "", ref: "", adr: "" };
  if (!m) return r;
  r.project = m[1].toUpperCase();
  if (m[2]) Object.assign(r, { view: "issue", ref: `${r.project}-${m[2]}` });
  else if (m[3]) Object.assign(r, { view: "adr", adr: `${r.project}-ADR-${m[3]}` });
  else if (m[4]) r.view = "settings";
  return r;
}

async function route() {
  const r = parseHash();
  const project = r.view === "issue" && state.project === "" ? "" : r.project;
  document.body.classList.toggle("overview", !project);

  if (r.view === "settings" && (state.view !== "settings" || project !== state.project)) {
    state.settingsDirty = false;
    drawn.settings = "";
    $("settings-saved").hidden = true;
    $("settings-error").hidden = true;
    $("delete-error").hidden = true;
  }
  if (project !== state.project || r.view !== state.view) {
    $("delete-dialog").close();
    $("delete-form").reset();
  }
  if (project !== state.project) {
    state.project = project;
    state.label = "";
    state.epic = "";
    state.hoveredEpic = "";
    $("project").value = project;
    renderLayoutToggle();
    renderNewIssueControls();
    await loadIssues();
  }
  if (r.view !== "issue" || r.ref !== state.ref) endEdit();
  if (r.view !== "adr" || r.adr !== state.adr) endADREdit();

  state.view = r.view;
  state.ref = r.ref;
  state.adr = r.adr;
  applyLayout();
  markSelected();
  await loadDetail();
}

function showModal(open) {
  const dlg = $("issue-modal");
  if (open) {
    if (dlg.open) return;
    dlg.append($("issue"));
    dlg.showModal();
    dlg.focus();
  } else {
    if (dlg.open) dlg.close();
    if ($("issue").parentElement === dlg) $("no-issue").after($("issue"));
  }
}

const layoutScope = () => (state.project ? "project" : "overview");

function layout() {
  let v = "";
  try {
    v = localStorage.getItem(`et.layout.${layoutScope()}`);
  } catch {}
  return LAYOUTS.includes(v) ? v : LAYOUTS[state.project ? 1 : 0];
}

function applyLayout() {
  const mode = layout();
  const single = mode !== "list";
  document.body.classList.toggle("stats", mode === "stats");
  document.body.classList.toggle("single", single && (state.view === "" || state.view === "issue"));
  state.modal = single && state.view === "issue";
  showModal(state.modal);
}

function renderLayoutToggle() {
  const current = layout();
  $("layout").replaceChildren(
    ...LAYOUTS.map((v) =>
      el(
        "button",
        {
          type: "button",
          class: "chip",
          "aria-pressed": String(v === current),
          onclick: () => {
            try {
              localStorage.setItem(`et.layout.${layoutScope()}`, v);
            } catch {}
            renderLayoutToggle();
            applyLayout();
            guard(loadIssues);
            guard(loadDetail);
          },
        },
        v
      )
    )
  );
}

// --- Projects ---

async function loadProjects() {
  const seq = ++seqs.projects;
  const projects = await api("GET", "/projects");
  if (seq !== seqs.projects) return false;
  state.projects = projects;
  renderNewIssueControls();
  if (!changed("projects", state.projects)) return true;

  const sel = $("project");
  sel.replaceChildren(
    el("option", { value: "" }, "All projects"),
    ...state.projects.map((p) => el("option", { value: p.key }, `${p.key} · ${p.name}`))
  );
  sel.value = state.project ?? "";
  const hasProjects = state.projects.length > 0;
  $("list-pane").classList.toggle("disabled", !hasProjects);
  $("settings-button").disabled = !hasProjects;
  $("empty").textContent = hasProjects ? "No issues match." : "No projects yet. Create one to get started.";
  return true;
}

function renderNewIssueControls() {
  $("new-issue").kind.hidden = isEpicProject(state.project);
  updateNewIssueEpicVisibility();
}

function updateNewIssueEpicVisibility() {
  const f = $("new-issue");
  f.epic.hidden = isEpicProject(state.project) || f.kind.value === "epic";
}

// --- Issue list & filters ---

const statusChips = (set, onToggle) =>
  STATUSES.map((s) =>
    el(
      "button",
      {
        type: "button",
        class: `chip ${s}`,
        "aria-pressed": String(set.has(s)),
        onclick: () => {
          set.has(s) ? set.delete(s) : set.add(s);
          onToggle();
        },
      },
      statusText(s)
    )
  );

function renderStatusChips() {
  $("statuses").replaceChildren(
    ...statusChips(state.statuses, () => {
      renderStatusChips();
      guard(loadIssues);
    })
  );
}

async function fetchEpics(project) {
  if (!project) {
    const all = await api("GET", "/issues").catch(() => []);
    const epics = all.filter((e) => e.kind === "epic");
    const active = (e) => ACTIVE_STATUSES.includes(e.status);
    return [...epics.filter(active), ...epics.filter((e) => !active(e))];
  }
  const keys = state.projects.filter((p) => p.kind === "epic").map((p) => p.key);
  if (!keys.includes(project)) keys.push(project);
  const lists = await Promise.all(keys.map((k) => api("GET", `/projects/${k}/issues`).catch(() => [])));
  const active = (e) => ACTIVE_STATUSES.includes(e.status);
  const epics = lists.flat().filter((e) => e.kind === "epic");
  return [...epics.filter(active), ...epics.filter((e) => !active(e))];
}

function epicOptionLabel(e) {
  const finished = e.status && !ACTIVE_STATUSES.includes(e.status) ? ` (${statusText(e.status)})` : "";
  return `${e.ref}${e.title ? ` · ${e.title}` : ""}${finished}`;
}

function renderEpicFilter(epics) {
  let opts = epics.map((e) => ({ ref: e.ref, title: e.title, status: e.status }));
  if (state.epic && !opts.some((e) => e.ref === state.epic)) {
    opts = [...opts, { ref: state.epic, title: "", status: "" }];
  }
  if (changed("epicFilter", opts)) {
    $("epic-filter").replaceChildren(
      el("option", { value: "" }, "All epics"),
      ...opts.map((e) => el("option", { value: e.ref }, epicOptionLabel(e)))
    );
  }
  $("epic-filter").value = state.epic;

  if (state.project && !isEpicProject(state.project)) {
    const newOpts = epics.map((e) => ({ ref: e.ref, title: e.title, status: e.status }));
    if (changed("newIssueEpics", newOpts)) {
      const prev = $("new-issue").epic.value;
      $("new-issue").epic.replaceChildren(
        el("option", { value: "" }, "No epic"),
        ...newOpts.map((e) => el("option", { value: e.ref }, epicOptionLabel(e)))
      );
      if (newOpts.some((e) => e.ref === prev)) $("new-issue").epic.value = prev;
    }
  }
}

function renderLabelFilter(labels) {
  if (state.label && !labels.includes(state.label)) labels = [...labels, state.label];
  if (!changed("labels", labels)) return;
  $("label-filter").replaceChildren(
    el("option", { value: "" }, "All labels"),
    ...labels.map((l) => el("option", { value: l }, l))
  );
  $("label-filter").value = state.label;
}

async function loadIssues() {
  const seq = ++seqs.issues;
  const project = state.project;
  const mode = layout();
  const base = project ? `/projects/${project}` : "";
  const q = new URLSearchParams();
  if (state.label) q.set("label", state.label);

  if (mode === "stats") {
    const [stats, labels] = await Promise.all([api("GET", `${base}/stats?${q}`), api("GET", `${base}/labels`)]);
    if (seq !== seqs.issues) return;
    renderLabelFilter(labels);
    renderStats(stats);
    return;
  }

  if (state.statuses.size) q.set("status", [...state.statuses].join(","));
  if (state.query) q.set("q", state.query);
  if (state.epic) q.set("epic", state.epic);

  const [issues, labels, epics] = await Promise.all([
    state.statuses.size ? api("GET", `${base}/issues?${q}`) : [],
    api("GET", `${base}/labels`),
    fetchEpics(project),
  ]);
  if (seq !== seqs.issues) return;

  renderLabelFilter(labels);
  renderEpicFilter(epics);

  const sort = state.sort;
  if (!changed("issues", { project, mode, sort, issues })) return;

  const { field, desc } = SORTS[sort];
  if (field) issues.sort((a, b) => (Date.parse(a[field]) - Date.parse(b[field])) * (desc ? -1 : 1));
  const epicIssues = issues.filter((i) => i.kind === "epic");
  const normalIssues = issues.filter((i) => i.kind !== "epic");
  const render = mode === "cards" ? issueCard : issueRow;
  const items = epicIssues.map(render);
  if (mode !== "cards" && epicIssues.length && normalIssues.length) {
    items.push(el("li", { class: "epic-divider", role: "separator", "aria-hidden": "true" }));
  }
  items.push(...normalIssues.map(render));
  $("issues").className = `issues ${mode}`;
  $("issues").replaceChildren(...items);
  $("empty").hidden = issues.length > 0;
  markSelected();
  markSessions();
  markEpicHighlight();
}

const labelTags = (i) =>
  i.labels.length ? [el("span", { class: "labels" }, ...i.labels.map((l) => el("span", { class: "tag" }, l)))] : [];

const progressText = (p) => `${p.done}/${p.total} done${p.closed ? `, ${p.closed} closed` : ""}`;

function progressBar(p) {
  return el(
    "span",
    { class: "progress" },
    el("progress", { value: p.done, max: Math.max(p.total, 1), "aria-label": "Epic progress" }),
    el("span", { class: "small muted" }, progressText(p))
  );
}

const epicProgress = (i) => (i.progress ? [progressBar(i.progress)] : []);
const epicPill = (i) => (i.kind === "epic" ? [el("span", { class: "epic-pill", title: "Epic" }, "◆ epic")] : []);

function sortTime(i) {
  const { field } = SORTS[state.sort];
  if (!field) return [];
  const what = field === "updated_at" ? "updated" : "created";
  return [el("span", { class: "time small muted", title: `${what} ${when(i[field])}` }, shortWhen(i[field]))];
}

function isLeaseStale(i) {
  return !!(i.lease_owner && i.lease_expires_at && new Date(i.lease_expires_at) <= new Date());
}

function leaseTag(i) {
  if (!i.lease_owner || !i.lease_expires_at) return [];
  const stale = isLeaseStale(i);
  const label = stale ? `${i.lease_owner} (stale)` : i.lease_owner;
  const title = stale
    ? `Lease expired ${when(i.lease_expires_at)}`
    : `Leased by ${i.lease_owner} until ${when(i.lease_expires_at)}`;
  return [el("span", { class: `tag lease${stale ? " stale" : ""}`, title }, label)];
}

function badgeText(i) {
  return isLeaseStale(i) ? `${statusText(i.status)} (stale)` : statusText(i.status);
}

function issueRow(i) {
  const isEpic = i.kind === "epic";
  const sub = [...epicPill(i), ...epicProgress(i), ...leaseTag(i), ...labelTags(i), ...sortTime(i)];
  return el(
    "li",
    { "data-ref": i.ref, ...(i.epic ? { "data-epic": i.epic } : {}), class: isEpic ? "epic" : "" },
    el(
      "a",
      { href: `#/${i.ref}` },
      el("span", { class: "ref" }, isEpic ? `◆ ${i.ref}` : i.ref),
      el("span", { class: "title" }, i.title),
      el("span", { class: `badge ${i.status}` }, badgeText(i)),
      ...(sub.length ? [el("span", { class: "sub" }, ...sub)] : [])
    )
  );
}

function issueCard(i) {
  const isEpic = i.kind === "epic";
  return el(
    "li",
    { "data-ref": i.ref, ...(i.epic ? { "data-epic": i.epic } : {}), class: isEpic ? "epic" : "" },
    el(
      "a",
      { href: `#/${i.ref}`, class: `card ${i.status}${isEpic ? " epic" : ""}` },
      ...(isEpic ? [el("span", { class: "card-head" }, ...epicPill(i))] : []),
      el("span", { class: "title" }, i.title),
      ...(i.body ? [el("span", { class: "desc" }, mdText(i.body))] : []),
      ...epicProgress(i),
      el(
        "span",
        { class: "foot" },
        el("span", { class: "ref" }, i.ref),
        ...leaseTag(i),
        ...labelTags(i),
        ...sortTime(i),
        el("span", { class: `badge ${i.status}` }, badgeText(i))
      )
    )
  );
}

// --- Stats ---

const SVG_NS = "http://www.w3.org/2000/svg";

function svg(tag, attrs = {}, ...children) {
  const n = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
  n.append(...children);
  return n;
}

function span(seconds) {
  const h = seconds / 3600;
  if (h < 1) return "<1h";
  if (h < 48) return `${Math.round(h)}h`;
  const d = h / 24;
  return d < 28 ? `${Math.round(d)}d` : `${Math.round(d / 7)}w`;
}

const weekDay = (t) => new Date(t).toLocaleDateString(undefined, { timeZone: "UTC", month: "short", day: "numeric" });

function renderStats(st) {
  if (!changed("stats", { project: state.project, st })) return;
  const opened = st.weeks.reduce((n, w) => n + w.opened, 0);
  const finished = st.weeks.reduce((n, w) => n + w.done + w.closed, 0);
  const n = st.weeks.length;
  const time = (d) => (d.count ? span(d.median_seconds) : "–");
  const timeNote = (d) => (d.count ? `p90 ${span(d.p90_seconds)} · ${d.count} done` : "none done yet");
  const tile = (label, value, note, cls = "") =>
    el(
      "div",
      { class: `tile ${cls}` },
      el("span", { class: "small muted" }, label),
      el("span", { class: "value" }, value),
      el("span", { class: "small muted" }, note)
    );

  $("stats").replaceChildren(
    el(
      "div",
      { class: "tiles" },
      tile("Open", String(st.open), "not started", "open"),
      tile("In progress", String(st.in_progress), "started", "in_progress"),
      tile("Review", String(st.review), "awaiting review", "review"),
      tile(`Last ${n} weeks`, `+${opened} / −${finished}`, "opened / finished"),
      tile("Lead time", time(st.lead_time), timeNote(st.lead_time)),
      tile("Cycle time", time(st.cycle_time), timeNote(st.cycle_time))
    ),
    el("h2", {}, "Opened and finished per week"),
    el(
      "div",
      { class: "legend small muted" },
      ...[
        ["opened", "opened"],
        ["done", "done"],
        ["closed", "closed"],
      ].map(([c, t]) => el("span", {}, el("i", { class: `swatch ${c}` }), t))
    ),
    weekChart(st.weeks),
    el(
      "p",
      { class: "small muted" },
      "Lead time runs from created to done, cycle time from first started to done; both are medians over the weeks shown. ",
      "Finished issues are pruned after a while, so older weeks may undercount."
    ),
    el("h2", {}, "Oldest unfinished"),
    st.oldest_open.length
      ? el(
          "ul",
          { class: "issues" },
          ...st.oldest_open.map((i) =>
            el(
              "li",
              { "data-ref": i.ref },
              el(
                "a",
                { href: `#/${i.ref}` },
                el("span", { class: "ref" }, i.ref),
                el("span", { class: "title" }, i.title),
                el("span", { class: `badge ${i.status}` }, statusText(i.status)),
                el(
                  "span",
                  { class: "sub small muted", title: `created ${when(i.created_at)}` },
                  `${span((Date.now() - Date.parse(i.created_at)) / 1000)} old`
                )
              )
            )
          )
        )
      : el("p", { class: "muted" }, "Nothing unfinished.")
  );
}

function weekChart(weeks) {
  const W = 640;
  const H = 200;
  const left = 28;
  const bottom = 22;
  const top = 8;
  const plotH = H - top - bottom;
  const max = Math.max(1, ...weeks.map((w) => Math.max(w.opened, w.done + w.closed)));
  const step = Math.max(1, Math.ceil(max / 4));
  const yMax = step * Math.ceil(max / step);
  const y = (v) => top + plotH - (v / yMax) * plotH;
  const gw = (W - left) / weeks.length;
  const bw = Math.min(18, gw * 0.36);

  const grid = [];
  for (let v = 0; v <= yMax; v += step) {
    grid.push(
      svg("line", { class: "grid", x1: left, x2: W, y1: y(v), y2: y(v) }),
      svg("text", { class: "axis", x: left - 6, y: y(v) + 4, "text-anchor": "end" }, String(v))
    );
  }

  const bar = (cls, x, from, v, tip) =>
    v
      ? [
          svg(
            "rect",
            { class: `bar ${cls}`, x, y: y(from + v), width: bw, height: y(from) - y(from + v) },
            svg("title", {}, tip)
          ),
        ]
      : [];

  const labelEvery = Math.ceil(weeks.length / 13);
  const groups = weeks.map((w, i) => {
    const x = left + i * gw + gw / 2;
    const day = weekDay(w.start);
    return svg(
      "g",
      {},
      ...bar("opened", x - bw - 1, 0, w.opened, `week of ${day}: ${w.opened} opened`),
      ...bar("done", x + 1, 0, w.done, `week of ${day}: ${w.done} done`),
      ...bar("closed", x + 1, w.done, w.closed, `week of ${day}: ${w.closed} closed`),
      ...(i % labelEvery ? [] : [svg("text", { class: "axis", x, y: H - 6, "text-anchor": "middle" }, day)])
    );
  });

  const total = (k) => weeks.reduce((n, w) => n + w[k], 0);
  return svg(
    "svg",
    {
      class: "chart",
      viewBox: `0 0 ${W} ${H}`,
      role: "img",
      "aria-label": `Per week over ${weeks.length} weeks: ${total("opened")} opened, ${total("done")} done, ${total("closed")} closed`,
    },
    ...grid,
    ...groups
  );
}

// --- Sessions ---

const SESSION_TEXT = { working: "working", waiting: "waiting on you", idle: "idle", stale: "quiet" };
const AGENT_TEXT = { "": "Claude Code", antigravity: "Antigravity" };

function ago(t) {
  const s = Math.max(0, Math.round((Date.now() - Date.parse(t)) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  return `${Math.floor(s / 3600)}h`;
}

async function loadSessions() {
  const seq = ++seqs.sessions;
  const sessions = await api("GET", "/sessions");
  if (seq !== seqs.sessions) return;
  state.sessions = sessions;
  const view = sessions.map((s) => ({ ...s, age: ago(s.seen_at) }));
  if (!changed("sessions", view)) return;
  $("sessions-pane").hidden = view.length === 0;
  $("sessions").replaceChildren(...view.map(sessionItem));
  renderSessionsToggle();
  markSessions();
}

function sessionsCollapsed() {
  try {
    return localStorage.getItem("et.sessions.collapsed") === "1";
  } catch {
    return false;
  }
}

function renderSessionsToggle() {
  const collapsed = sessionsCollapsed();
  const waiting = state.sessions.filter((s) => s.state === "waiting").length;
  $("sessions").hidden = collapsed;
  $("sessions-toggle").setAttribute("aria-expanded", String(!collapsed));
  $("sessions-toggle").replaceChildren(
    `${collapsed ? "▸" : "▾"} Sessions · ${state.sessions.length}`,
    ...(waiting ? [" · ", el("span", { class: "live waiting" }, `${waiting} waiting on you`)] : [])
  );
}

function sessionItem(s) {
  const what = s.issue
    ? el("a", { href: `#/${s.issue}`, class: "ref" }, s.issue)
    : el("span", { class: "muted" }, s.project || s.repo || "no project");
  const tool = s.tool && s.state !== "idle" ? s.tool : "";
  const detail = [tool, s.dir, s.host, s.age].filter(Boolean).join(" · ");
  const agent = AGENT_TEXT[s.agent || ""] || s.agent;
  return el(
    "li",
    { class: `session ${s.state}`, title: `${agent} session ${s.id}` },
    el(
      "span",
      { class: "head" },
      el("span", { class: "live" }, SESSION_TEXT[s.state] || s.state),
      what,
      el("span", { class: "tag agent" }, agent)
    ),
    el("span", { class: "small muted detail", title: detail }, detail)
  );
}

function markSessions() {
  const byRef = new Map();
  for (const s of state.sessions) {
    if (s.issue && !byRef.has(s.issue)) byRef.set(s.issue, s);
  }
  for (const li of $("issues").children) {
    li.querySelector(".live")?.remove();
    const s = byRef.get(li.dataset.ref);
    if (!s) continue;
    const agent = AGENT_TEXT[s.agent || ""] || s.agent;
    const tag = el(
      "span",
      { class: `live ${s.state}`, title: `a ${agent} session is on this issue` },
      SESSION_TEXT[s.state] || s.state
    );
    const a = li.firstElementChild;
    let line = a.querySelector(".sub, .foot");
    if (!line) a.append((line = el("span", { class: "sub" })));
    line.prepend(tag);
  }
}

function markSelected() {
  for (const li of $("issues").children) {
    li.classList.toggle("selected", li.dataset.ref === state.ref);
  }
}

function markEpicHighlight() {
  const ref = state.hoveredEpic;
  for (const li of $("issues").children) {
    li.classList.toggle("epic-match", Boolean(ref) && li.dataset.epic === ref);
  }
}

function setHoveredEpic(ref) {
  if (state.hoveredEpic === ref) return;
  state.hoveredEpic = ref;
  markEpicHighlight();
}

// --- Detail pane ---

async function loadDetail() {
  const v = state.view;
  $("issue").hidden = v !== "issue";
  $("settings").hidden = v !== "settings";
  $("adr").hidden = v !== "adr";
  $("no-issue").hidden = v !== "";
  document.body.classList.toggle("has-issue", v !== "" && !state.modal);
  if (!v) document.title = "et";
  for (const a of document.querySelectorAll("#detail-pane .close, #issue .close")) a.href = `#/${state.project}`;
  await Promise.all([loadIssue(), loadSettings(), loadADR()]);
}

// --- Issue detail ---

async function loadIssue() {
  const seq = ++seqs.issue;
  if (state.view !== "issue") {
    drawn.issue = "";
    return;
  }
  if ($("issue").dataset.ref !== state.ref) {
    $("issue").classList.add("loading");
    $("issue-ref").textContent = state.ref;
    drawn.issue = "";
  }
  const project = state.ref.replace(/-\d+$/, "");
  const [i, epics] = await Promise.all([api("GET", `/issues/${state.ref}`), fetchEpics(project)]);
  if (seq !== seqs.issue) return;
  state.epics = epics;
  renderIssue(i);
  renderEpicPicker(i);
}

function renderEpicPicker(i) {
  const epic = i.kind === "epic";
  $("issue-epic").hidden = epic;
  if (epic) return;
  const opts = state.epics.map((e) => ({ ref: e.ref, title: e.title, status: e.status }));
  if (i.epic && !opts.some((e) => e.ref === i.epic)) opts.push({ ref: i.epic, title: "", status: "" });
  const sel = $("issue-epic-select");
  if (changed("epics", opts)) {
    sel.replaceChildren(
      el("option", { value: "" }, "none"),
      ...opts.map((e) => el("option", { value: e.ref }, epicOptionLabel(e)))
    );
  }
  sel.value = i.epic || "";
  const epicLink = $("issue-epic-link");
  epicLink.hidden = !i.epic;
  epicLink.href = `#/${i.epic || ""}`;
  epicLink.textContent = i.epic ? `Open ${i.epic}` : "";
}

function renderChildren() {
  $("child-statuses").replaceChildren(
    ...statusChips(state.childStatuses, () => {
      try {
        localStorage.setItem("et.childStatuses", [...state.childStatuses].join(","));
      } catch {}
      renderChildren();
    })
  );
  const shown = state.children.filter((c) => state.childStatuses.has(c.status));
  $("children").replaceChildren(
    ...shown.map((c) =>
      el(
        "li",
        { "data-ref": c.ref },
        el(
          "a",
          { href: `#/${c.ref}` },
          el("span", { class: "ref" }, c.ref),
          el("span", { class: "title" }, c.title),
          el("span", { class: `badge ${c.status}` }, statusText(c.status))
        )
      )
    )
  );
  if (!shown.length) {
    const text = state.children.length ? "No children match." : "No children yet.";
    $("children").append(el("li", { class: "muted" }, text));
  }
}

function renderIssue(i) {
  state.issue = i;
  if (!changed("issue", i)) return;
  $("issue").dataset.ref = i.ref;
  $("issue").classList.remove("loading");
  $("issue-ref").textContent = i.ref;
  $("back").href = `#/${state.project}`;
  $("issue-title").textContent = i.title;
  $("issue-meta").textContent = `Created ${when(i.created_at)} · updated ${when(i.updated_at)}`;
  const hasLease = !!(i.lease_owner && i.lease_expires_at);
  $("issue-lease").hidden = !hasLease;
  if (hasLease) {
    const stale = isLeaseStale(i);
    $("issue-lease").classList.toggle("stale", stale);
    $("issue-lease-text").textContent = stale
      ? `Leased by ${i.lease_owner} (expired ${when(i.lease_expires_at)})`
      : `Leased by ${i.lease_owner} until ${when(i.lease_expires_at)}`;
  }
  $("issue-body").replaceChildren(i.body ? md(i.body) : "No description.");
  $("issue-body").classList.toggle("muted", !i.body);

  const kind = $("issue-kind");
  kind.value = i.kind;
  kind.disabled = isEpicProject(i.project);
  kind.title = kind.disabled ? "Every issue in an epic project is an epic" : "";

  const epic = i.kind === "epic" && i.progress;
  $("issue-progress").hidden = !epic;
  $("issue-children").hidden = !epic;
  if (epic) {
    $("issue-progress").replaceChildren(progressBar(i.progress));
    state.children = i.children || [];
    renderChildren();
  }

  if (document.activeElement !== $("issue-labels")) $("issue-labels").value = i.labels.join(", ");
  $("issue-status").value = i.status;
  $("issue-status").className = i.status;

  const comments = i.comments || [];
  $("comments").replaceChildren(
    ...comments.map((c) =>
      el(
        "li",
        {},
        el("div", { class: "small muted" }, `${c.author || "anonymous"} · ${when(c.created_at)}`),
        el("div", { class: "body md" }, md(c.body))
      )
    )
  );
  if (!comments.length) $("comments").append(el("li", { class: "muted" }, "No comments yet."));
  document.title = `${i.ref} ${i.title} · et`;
}

async function patchDetail({ view, open, url, patch, load, render }) {
  const ref = open();
  drawn[view] = "";
  ++seqs[view];
  let data;
  try {
    data = await api("PATCH", url(ref), patch);
  } catch (err) {
    if (ref === open()) await load().catch(() => {});
    throw err;
  }
  ++seqs[view];
  if (ref === open()) render(data);
}

async function patchIssue(patch) {
  await patchDetail({
    view: "issue",
    open: () => state.ref,
    url: (ref) => `/issues/${ref}`,
    patch,
    load: loadIssue,
    render: (i) => {
      renderIssue(i);
      if (patch.labels) $("issue-labels").value = i.labels.join(", ");
      renderEpicPicker(i);
    },
  });
  await loadIssues();
}

async function releaseIssue() {
  const ref = state.ref;
  if (!ref) return;
  drawn.issue = "";
  ++seqs.issue;
  let data;
  try {
    data = await api("POST", `/issues/${ref}/release`, { force: true });
  } catch (err) {
    if (ref === state.ref) await loadIssue().catch(() => {});
    throw err;
  }
  ++seqs.issue;
  if (ref === state.ref) renderIssue(data);
  await loadIssues();
}

function editIssue() {
  const i = state.issue;
  if (state.editing || !i || i.ref !== state.ref) return;
  state.editing = i.ref;
  state.editLoaded = { title: i.title, body: i.body };
  $("issue-title-field").value = i.title;
  $("issue-edit").body.value = i.body;
  showEdit(true);
  $("issue-title-field").focus();
}

function endEdit() {
  if (!state.editing) return;
  state.editing = "";
  showEdit(false);
}

function showEdit(on) {
  $("issue-title").hidden = on;
  $("issue-body").hidden = on;
  $("issue-edit-button").hidden = on;
  $("issue-copy-button").hidden = on;
  $("issue-title-field").hidden = !on;
  $("issue-edit").hidden = !on;
  $("issue-edit-error").hidden = true;
}

async function copyIssue() {
  const i = state.issue;
  if (!i) return;
  const text = `# ${i.title}\n\n${i.body || ""}`.trimEnd() + "\n";
  const btn = $("issue-copy-button");
  let ok = true;
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    ok = copyFallback(text);
  }
  btn.textContent = ok ? "Copied" : "Copy failed";
  clearTimeout(btn.timer);
  btn.timer = setTimeout(() => {
    btn.textContent = "Copy";
  }, 1500);
}

function copyFallback(text) {
  const ta = el("textarea", { class: "sr-clipboard" });
  ta.value = text;
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand("copy");
  ta.remove();
  $("issue-copy-button").focus();
  return ok;
}

// --- Project settings & ADRs ---

function modeOptions(kind, modes) {
  return ["", ...modes].map((m) => el("option", { value: m }, MODE_LABELS[kind][m] || m));
}

async function loadSettings() {
  const seq = ++seqs.settings;
  if (state.view !== "settings") {
    drawn.settings = drawn.adrs = "";
    return;
  }
  const p = state.projects.find((item) => item.key === state.project);
  if (p) renderSettings(p);
  const adrs = await api("GET", `/projects/${state.project}/adrs`);
  if (seq !== seqs.settings) return;
  renderADRs(p, adrs);
}

function renderSettings(p) {
  if (state.settingsDirty || !changed("settings", p)) return;
  $("settings-key").textContent = p.key;
  $("settings-back").href = `#/${p.key}`;
  $("settings-name").textContent = p.name;
  $("settings-description").textContent = p.description;
  $("settings-description").hidden = !p.description;
  const f = $("settings-form");
  f.description.value = p.description;
  f.kind.value = p.kind;
  f.glossary.value = p.glossary;
  f.adrs.value = p.adrs;
  f.notes.value = p.notes;
  state.settingsLoaded = {
    description: p.description,
    kind: p.kind,
    glossary: p.glossary,
    adrs: p.adrs,
    notes: p.notes,
  };
  document.title = `${p.key} settings · et`;
}

function adrsHint(mode, count) {
  if (mode === "repo") return "This project keeps its ADRs in the repo, under docs/adr/.";
  if (mode === "off") return "This project keeps no ADRs.";
  if (mode === "" && !count) return "ADR mode not set yet: an agent or user sets it when the first ADR is added.";
  if (!count) return "No ADRs yet.";
  return "";
}

function renderADRs(p, adrs) {
  const mode = p ? p.adrs : "";
  if (!changed("adrs", { mode, adrs })) return;
  const hint = adrsHint(mode, adrs.length);
  $("adrs-hint").textContent = hint;
  $("adrs-hint").hidden = !hint;
  $("adrs").replaceChildren(
    ...adrs.map((a) =>
      el(
        "li",
        {},
        el(
          "a",
          { href: `#/${a.ref}` },
          el("span", { class: "ref" }, a.ref),
          el("span", { class: "title" }, a.title),
          el("span", { class: `badge ${a.status}` }, a.status)
        )
      )
    )
  );
}

async function loadADR() {
  const seq = ++seqs.adr;
  if (state.view !== "adr") {
    drawn.adr = "";
    return;
  }
  const a = await api("GET", `/adrs/${state.adr}`);
  if (seq !== seqs.adr) return;
  renderADR(a);
}

function renderADR(a) {
  state.adrCurrent = a;
  if (!changed("adr", a)) return;
  $("adr-ref").textContent = a.ref;
  $("adr-back").href = `#/${a.project}/settings`;
  $("adr-status").value = a.status;
  $("adr-status").className = a.status;
  $("adr-title").textContent = a.title;
  $("adr-meta").textContent = `Created ${when(a.created_at)} · updated ${when(a.updated_at)}`;
  $("adr-body").replaceChildren(a.body ? md(a.body) : "No text.");
  $("adr-body").classList.toggle("muted", !a.body);
  document.title = `${a.ref} ${a.title} · et`;
}

function editADR() {
  const a = state.adrCurrent;
  if (state.adrEditing || !a || a.ref !== state.adr) return;
  state.adrEditing = a.ref;
  state.adrLoaded = { title: a.title, body: a.body };
  $("adr-title-field").value = a.title;
  $("adr-edit").body.value = a.body;
  showADREdit(true);
  $("adr-title-field").focus();
}

function endADREdit() {
  if (!state.adrEditing) return;
  state.adrEditing = "";
  showADREdit(false);
}

function showADREdit(on) {
  $("adr-title").hidden = on;
  $("adr-body").hidden = on;
  $("adr-edit-button").hidden = on;
  $("adr-title-field").hidden = !on;
  $("adr-edit").hidden = !on;
  $("adr-edit-error").hidden = true;
}

// --- Server version & polling ---

async function loadVersion() {
  const seq = ++seqs.version;
  const h = await api("GET", "/healthz");
  if (seq !== seqs.version) return;
  const v = (h && h.version) || "";
  $("version").textContent = v;
  $("version").hidden = !v;
  const u = h && h.update;
  const link = $("update-link");
  if (u && u.available && u.latest) {
    link.textContent = `update: ${u.latest}`;
    if (typeof u.url === "string" && /^https?:\/\//i.test(u.url)) link.href = u.url;
    else link.removeAttribute("href");
    link.title = u.current ? `Update available (${u.current} -> ${u.latest})` : `Update available (${u.latest})`;
    link.hidden = false;
  } else {
    link.textContent = "";
    link.removeAttribute("href");
    link.removeAttribute("title");
    link.hidden = true;
  }
}

const POLL_MS = 5000;
let refreshing = false;
let pollFailed = false;

async function refresh() {
  if (refreshing || document.hidden) return;
  refreshing = true;
  try {
    if (!(await loadProjects())) return;
    pollFailed = false;
    if (state.project && !state.projects.some((p) => p.key === state.project)) {
      location.hash = "#/";
      return;
    }
    await Promise.all([loadIssues(), loadSessions(), loadDetail(), loadVersion()]);
  } catch (err) {
    if (!pollFailed) toast(`Live update failed: ${err.message}`);
    pollFailed = true;
  } finally {
    refreshing = false;
  }
}

// --- Wiring ---

function submitOnCtrlEnter(textarea) {
  textarea.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) e.target.form.requestSubmit();
  });
}

function init() {
  $("issue-status").append(...STATUSES.map((s) => el("option", { value: s }, statusText(s))));
  $("issue-kind").append(...ISSUE_KINDS.map((k) => el("option", { value: k }, k)));
  $("new-issue").kind.append(...ISSUE_KINDS.map((k) => el("option", { value: k }, k)));
  $("adr-status").append(...ADR_STATUSES.map((s) => el("option", { value: s }, s)));
  $("settings-form").glossary.append(...modeOptions("glossary", GLOSSARY_MODES));
  $("settings-form").adrs.append(...modeOptions("adrs", ADR_MODES));
  const kindOptions = () => PROJECT_KINDS.map((k) => el("option", { value: k }, KIND_LABELS[k]));
  $("settings-form").kind.append(...kindOptions());
  $("project-form").kind.append(...kindOptions());

  renderStatusChips();

  try {
    $("new-comment").author.value = localStorage.getItem("et.author") || "";
    const cs = localStorage.getItem("et.childStatuses");
    if (cs !== null) state.childStatuses = new Set(cs.split(",").filter((s) => STATUSES.includes(s)));
    const sort = localStorage.getItem("et.sort");
    if (Object.hasOwn(SORTS, sort ?? "")) state.sort = sort;
  } catch {}

  $("sessions-toggle").addEventListener("click", () => {
    try {
      localStorage.setItem("et.sessions.collapsed", sessionsCollapsed() ? "0" : "1");
    } catch {}
    renderSessionsToggle();
  });

  $("sort").append(...Object.entries(SORTS).map(([k, s]) => el("option", { value: k }, s.text)));
  $("sort").value = state.sort;
  $("sort").addEventListener("change", (e) => {
    state.sort = e.target.value;
    try {
      localStorage.setItem("et.sort", state.sort);
    } catch {}
    guard(loadIssues);
  });

  $("project").addEventListener("change", (e) => {
    location.hash = `#/${e.target.value}`;
  });

  let searchTimer;
  $("search").addEventListener("input", (e) => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      state.query = e.target.value.trim();
      guard(loadIssues);
    }, 200);
  });

  $("label-filter").addEventListener("change", (e) => {
    state.label = e.target.value;
    guard(loadIssues);
  });

  $("epic-filter").addEventListener("change", (e) => {
    state.epic = e.target.value;
    guard(loadIssues);
  });

  $("issues").addEventListener("mouseover", (e) => {
    const epic = e.target.closest("li.epic");
    setHoveredEpic(epic ? epic.dataset.ref : "");
  });
  $("issues").addEventListener("mouseleave", () => setHoveredEpic(""));

  $("new-issue").kind.addEventListener("change", updateNewIssueEpicVisibility);

  $("issue-labels").addEventListener("change", (e) => guard(() => patchIssue({ labels: splitLabels(e.target.value) })));
  $("issue-status").addEventListener("change", (e) => guard(() => patchIssue({ status: e.target.value })));
  $("issue-release-button").addEventListener("click", () => guard(releaseIssue));
  $("issue-kind").addEventListener("change", (e) =>
    guard(async () => {
      await patchIssue({ kind: e.target.value });
      await loadIssue();
    })
  );
  $("issue-epic-select").addEventListener("change", (e) => guard(() => patchIssue({ epic: e.target.value })));

  $("issue-edit-button").addEventListener("click", editIssue);
  $("issue-copy-button").addEventListener("click", copyIssue);
  $("issue-edit-cancel").addEventListener("click", endEdit);
  for (const f of [$("issue-title-field"), $("issue-edit").body]) {
    f.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      endEdit();
      $("issue-edit-button").focus();
    });
  }
  submitOnCtrlEnter($("issue-edit").body);
  $("issue-edit").addEventListener("submit", (e) => {
    e.preventDefault();
    const ref = state.editing;
    if (!ref) return;
    const err = $("issue-edit-error");
    const title = $("issue-title-field").value.trim();
    if (!title) {
      err.textContent = "The title can't be empty.";
      err.hidden = false;
      $("issue-title-field").focus();
      return;
    }
    const patch = {};
    if (title !== state.editLoaded.title) patch.title = title;
    if (e.target.body.value !== state.editLoaded.body) patch.body = e.target.body.value;
    guard(async () => {
      if (Object.keys(patch).length) {
        try {
          await patchIssue(patch);
        } catch (x) {
          if (state.editing !== ref) throw x;
          err.textContent = x.message;
          err.hidden = false;
          return;
        }
      }
      if (state.editing === ref) endEdit();
    });
  });

  $("new-issue").addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    guard(async () => {
      const payload = {
        title: f.title.value,
        body: f.body.value,
        labels: splitLabels(f.labels.value),
        ...(isEpicProject(state.project) ? {} : { kind: f.kind.value }),
      };
      if (!isEpicProject(state.project) && f.kind.value !== "epic" && f.epic.value) {
        payload.epic = f.epic.value;
      }
      const i = await api("POST", `/projects/${state.project}/issues`, payload);
      f.reset();
      updateNewIssueEpicVisibility();
      state.statuses.add(i.status);
      renderStatusChips();
      await loadIssues();
      location.hash = `#/${i.ref}`;
    });
  });
  submitOnCtrlEnter($("new-issue").body);

  $("new-comment").addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    const author = f.author.value.trim();
    try {
      localStorage.setItem("et.author", author);
    } catch {}
    guard(async () => {
      await api("POST", `/issues/${state.ref}/comments`, { author, body: f.body.value });
      f.body.value = "";
      await loadIssue();
    });
  });
  submitOnCtrlEnter($("new-comment").body);

  $("settings-button").addEventListener("click", () => {
    if (state.project) location.hash = `#/${state.project}/settings`;
  });

  $("settings-form").addEventListener("input", () => {
    state.settingsDirty = true;
    $("settings-saved").hidden = true;
    $("settings-error").hidden = true;
  });
  submitOnCtrlEnter($("settings-form").notes);
  $("settings-form").addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    const key = state.project;
    const patch = {};
    for (const k of ["description", "kind", "glossary", "adrs", "notes"]) {
      if (f[k].value !== state.settingsLoaded[k]) patch[k] = f[k].value;
    }
    guard(async () => {
      if (Object.keys(patch).length) {
        try {
          await api("PATCH", `/projects/${key}`, patch);
        } catch (err) {
          $("settings-error").textContent = err.message;
          $("settings-error").hidden = false;
          return;
        }
      }
      if (key !== state.project || state.view !== "settings") return;
      state.settingsDirty = false;
      drawn.settings = "";
      await loadProjects();
      await loadSettings();
      $("settings-saved").hidden = false;
    });
  });

  $("adr-status").addEventListener("change", (e) =>
    guard(() =>
      patchDetail({
        view: "adr",
        open: () => state.adr,
        url: (ref) => `/adrs/${ref}`,
        patch: { status: e.target.value },
        load: loadADR,
        render: renderADR,
      })
    )
  );

  $("adr-edit-button").addEventListener("click", editADR);
  $("adr-edit-cancel").addEventListener("click", endADREdit);
  for (const f of [$("adr-title-field"), $("adr-edit").body]) {
    f.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      endADREdit();
      $("adr-edit-button").focus();
    });
  }
  submitOnCtrlEnter($("adr-edit").body);
  $("adr-edit").addEventListener("submit", (e) => {
    e.preventDefault();
    const ref = state.adrEditing;
    if (!ref) return;
    const err = $("adr-edit-error");
    const title = $("adr-title-field").value.trim();
    if (!title) {
      err.textContent = "The title can't be empty.";
      err.hidden = false;
      $("adr-title-field").focus();
      return;
    }
    const patch = {};
    if (title !== state.adrLoaded.title) patch.title = title;
    if (e.target.body.value !== state.adrLoaded.body) patch.body = e.target.body.value;
    guard(async () => {
      if (Object.keys(patch).length) {
        try {
          await patchDetail({
            view: "adr",
            open: () => state.adr,
            url: (r) => `/adrs/${r}`,
            patch,
            load: loadADR,
            render: renderADR,
          });
        } catch (x) {
          if (state.adrEditing !== ref) throw x;
          err.textContent = x.message;
          err.hidden = false;
          return;
        }
      }
      if (state.adrEditing === ref) endADREdit();
    });
  });

  $("new-adr").addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    const key = state.project;
    const p = state.projects.find((item) => item.key === key);
    const mode = p ? p.adrs : "";
    if (
      (mode === "repo" || mode === "off") &&
      !confirm(`${key}'s ADR mode is "${mode}", so tooling won't read ADRs kept in et. Add it here anyway?`)
    ) {
      return;
    }
    guard(async () => {
      const a = await api("POST", `/projects/${key}/adrs`, { title: f.title.value, body: f.body.value });
      f.reset();
      toast(`Added ${a.ref}.`);
      if (key === state.project && state.view === "settings") await loadSettings();
    });
  });
  submitOnCtrlEnter($("new-adr").body);

  const delDlg = $("delete-dialog");
  const delForm = $("delete-form");
  const delButton = delForm.querySelector("[type=submit]");
  let delKey = "";
  const keyTyped = () => delKey !== "" && delForm.key.value.trim() === delKey;
  const showDeleteError = (key, msg) => {
    if (key !== state.project || state.view !== "settings") return toast(msg);
    $("delete-error").textContent = msg;
    $("delete-error").hidden = false;
  };
  let delOpening = false;
  $("delete-project").addEventListener("click", () => {
    if (delDlg.open || delOpening) return;
    const key = state.project;
    $("delete-error").hidden = true;
    delOpening = true;
    guard(async () => {
      let issues, adrs;
      try {
        [issues, adrs] = await Promise.all([
          api("GET", `/projects/${key}/issues`),
          api("GET", `/projects/${key}/adrs`),
        ]);
      } catch (err) {
        showDeleteError(key, err.message);
        return;
      } finally {
        delOpening = false;
      }
      if (key !== state.project || state.view !== "settings") return;
      const p = state.projects.find((item) => item.key === key);
      const count = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
      let summary = `This deletes ${count(issues.length, "issue")}, with their comments, and ${count(adrs.length, "ADR")}. It can't be undone.`;
      if (p && p.kind === "epic") summary += " Children of its epics in other projects stay, without their epic.";
      delKey = key;
      $("delete-key").textContent = key;
      $("delete-summary").textContent = summary;
      delForm.reset();
      delButton.disabled = true;
      delDlg.showModal();
    });
  });
  delForm.key.addEventListener("input", () => {
    delButton.disabled = !keyTyped();
  });
  $("delete-cancel").addEventListener("click", () => delDlg.close());
  delDlg.addEventListener("close", () => {
    delKey = "";
  });
  delForm.addEventListener("submit", (e) => {
    e.preventDefault();
    if (!keyTyped()) return;
    const key = delKey;
    delDlg.close();
    guard(async () => {
      try {
        await api("DELETE", `/projects/${key}?force=1`);
      } catch (err) {
        showDeleteError(key, err.message);
        return;
      }
      await loadProjects();
      toast(`Deleted ${key}.`);
      location.hash = "#/";
    });
  });

  const dlg = $("project-dialog");
  $("new-project").addEventListener("click", () => dlg.showModal());
  $("project-cancel").addEventListener("click", () => dlg.close());
  $("project-form").addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    guard(async () => {
      const p = await api("POST", "/projects", {
        key: f.key.value.trim().toUpperCase(),
        name: f.name.value.trim(),
        description: f.description.value.trim(),
        kind: f.kind.value,
      });
      dlg.close();
      f.reset();
      await loadProjects();
      location.hash = `#/${p.key}`;
    });
  });

  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !state.view || e.target.closest("input, textarea, select, dialog")) return;
    location.hash = `#/${state.project}`;
  });

  const modal = $("issue-modal");
  modal.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    e.preventDefault();
    if (!e.target.closest("input, textarea, select")) location.hash = `#/${state.project}`;
  });
  modal.addEventListener("close", () => {
    if (state.modal) location.hash = `#/${state.project}`;
  });
  let downOnBackdrop = false;
  modal.addEventListener("mousedown", (e) => {
    downOnBackdrop = e.target === modal;
  });
  modal.addEventListener("click", (e) => {
    if (downOnBackdrop && e.target === modal) location.hash = `#/${state.project}`;
  });

  window.addEventListener("hashchange", () => guard(route));
  document.addEventListener("visibilitychange", refresh);
  setInterval(refresh, POLL_MS);

  guard(async () => {
    await loadProjects();
    await Promise.all([route(), loadSessions(), loadVersion()]);
  });
}

init();
