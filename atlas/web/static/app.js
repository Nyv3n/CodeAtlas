"use strict";
/* CodeAtlas web interface: minimal proof-of-concept design (see docs/gui-spec.md).
   Plain DOM, no framework, no inline HTML from data: every value is set as text. */

const state = { me: null, csrf: "", project: sessionStorage.getItem("project") || "", projects: [] };
const main = () => document.getElementById("main");

function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "on") for (const [ev, fn] of Object.entries(v)) e.addEventListener(ev, fn);
    else if (k === "class") e.className = v;
    else if (v === true) e.setAttribute(k, "");
    else if (v !== false && v != null) e.setAttribute(k, v);
  }
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false) e.append(kid.nodeType ? kid : String(kid));
  return e;
}
const link = (href, text) => el("a", { href }, text);
const when = (ts) => (ts ? new Date(ts * 1000).toLocaleString() : "");
const enc = encodeURIComponent;

async function api(method, path, body, raw) {
  const opt = { method, headers: {}, credentials: "same-origin" };
  if (method !== "GET") opt.headers["X-CSRF-Token"] = state.csrf;
  if (raw) opt.body = body;
  else if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
  const r = await fetch(path, opt);
  let data = null;
  try { data = await r.json(); } catch (e) { data = null; }
  if (r.status === 401) { state.me = null; renderSignIn(); throw new Error("signed out"); }
  if (!r.ok) throw new Error((data && data.message) || `request failed (${r.status})`);
  return data;
}
const withProject = (path) => (state.project ? path + (path.includes("?") ? "&" : "?") + "project=" + state.project : path);

function notice(text, cls) { return el("p", { class: cls || "notice" }, text); }
function fail(e) { if (e.message !== "signed out") main().prepend(notice(e.message, "error")); }
function act(fn) { return async (ev) => { if (ev && ev.preventDefault) ev.preventDefault(); try { await fn(ev); } catch (e) { fail(e); } }; }
function sure(text, fn) { return act(async () => { if (window.confirm(text)) await fn(); }); }
function button(text, fn, cls) { return el("button", { type: "button", class: cls, on: { click: fn } }, text); }

function table(heads, rows, empty) {
  if (!rows.length) return el("p", { class: "empty" }, empty || "Nothing here yet.");
  return el("table", {}, el("thead", {}, el("tr", {}, heads.map((h) => el("th", {}, h)))),
    el("tbody", {}, rows.map((r) => el("tr", {}, r.map((c) => el("td", {}, c))))));
}
function form(fields, submit, onSubmit) {
  const f = el("form", { on: { submit: act(async () => { await onSubmit(Object.fromEntries(new FormData(f)), f); }) } });
  for (const x of fields) {
    let input;
    if (x.options) input = el("select", { name: x.name }, x.options.map((o) => el("option", { value: o[0], selected: o[0] === x.value }, o[1])));
    else if (x.type === "textarea") input = el("textarea", { name: x.name, rows: x.rows || 8, placeholder: x.placeholder }, x.value || "");
    else input = el("input", { name: x.name, type: x.type || "text", value: x.value, placeholder: x.placeholder, required: !!x.required });
    f.append(el("label", {}, x.label + " ", input));
  }
  f.append(el("button", { type: "submit" }, submit));
  return f;
}
function secretBox(title, secret, extra) {
  return el("div", { class: "secret" }, el("strong", {}, title), el("p", {}, "Shown once. Copy it now; it cannot be shown again."),
    el("code", {}, secret), button("Copy", () => navigator.clipboard.writeText(secret)), extra || null);
}
function fill(node, ...kids) { node.replaceChildren(...kids.flat(Infinity).filter((k) => k != null && k !== false)); }
function page(title, ...kids) { fill(main(), el("h1", {}, title), kids); }
async function pollJob(id, out) {
  for (;;) {
    const j = await api("GET", "/api/jobs/" + id);
    out.textContent = `Job ${id}: ${j.status} ${j.progress || ""} ${j.error || ""} ${j.status === "done" ? JSON.stringify(j.counts) : ""}`;
    if (j.status === "done" || j.status === "failed") return j;
    await new Promise((r) => setTimeout(r, 1500));
  }
}

/* ---------------------------------------------------------------- sign-in and navigation */
function renderSignIn() {
  document.getElementById("top").replaceChildren();
  const next = "/" + (location.hash || "");
  page("CodeAtlas", el("p", {}, "Sign in to continue."), link("/auth/login?next=" + enc(next), "Sign in with Google"));
}
function renderNav() {
  const items = [["#/libraries", "Libraries"], ["#/projects", "Projects"], ["#/browse", "Browse"], ["#/search", "Search"],
    ["#/check", "Check code"], ["#/versions", "Versions"], ["#/requests", "My requests"], ["#/tokens", "Indexing tokens"]];
  const admin = [["#/admin/members", "Members"], ["#/admin/hosts", "Source hosts"], ["#/admin/audit", "Audit log"],
    ["#/admin/usage", "Usage and evals"], ["#/admin/import", "Import and backup"]];
  const sel = el("select", { on: { change: () => { state.project = sel.value; sessionStorage.setItem("project", sel.value); route(); } } },
    el("option", { value: "" }, "Everything I can read"),
    state.projects.map((p) => el("option", { value: p.id, selected: String(p.id) === state.project }, "Project: " + p.name)));
  document.getElementById("top").replaceChildren(
    el("nav", {}, items.map((i) => link(i[0], i[1])), state.me.role === "admin" ? [el("span", {}, " | Administration: "), admin.map((i) => link(i[0], i[1]))] : null),
    el("div", { class: "who" }, el("label", {}, "View: ", sel), " ", state.me.email, " ",
      button("Sign out", act(async () => { await api("POST", "/auth/logout", {}); state.me = null; renderSignIn(); }))));
}
async function loadProjects() { state.projects = (await api("GET", "/api/projects")).projects; if (state.me) renderNav(); }

/* ---------------------------------------------------------------- libraries */
async function libraries() {
  const libs = (await api("GET", "/api/libraries")).libraries;
  page("Libraries",
    table(["Name", "Language", "Visibility", "Owner", "Your access", "Releases"], libs.map((l) => [
      link("#/library/" + l.id, l.name), l.language, l.visibility, l.owner.email, l.access,
      l.releases.map((r) => r.version).join(", ") || "none"]), "No libraries yet. Create one below, then index a release into it."),
    el("h2", {}, "Create a library"),
    form([{ name: "name", label: "Name", required: true }, { name: "language", label: "Language", options: [["java", "Java"], ["csharp", "C#"]] }],
      "Create", async (v) => { const l = await api("POST", "/api/libraries", v); location.hash = "#/library/" + l.id; }));
}

async function library(id) {
  const l = await api("GET", "/api/libraries/" + id);
  const status = el("p", { class: "notice" });
  const parts = [el("p", {}, `${l.language}, ${l.visibility}, owner ${l.owner.email}, your access: ${l.access}`), status];
  parts.push(el("h2", {}, "Releases"), table(["Version", "Entries", "Language version", "Came in by", "Indexed", ""], l.releases.map((r) => [
    r.version, r.entries, (r.language_version || "unknown") + (r.language_version_source ? ` (${r.language_version_source})` : ""),
    r.channel + (r.source_ref ? " " + r.source_ref : ""), when(r.indexed_at),
    l.can_maintain ? [button("Set language version", act(async () => {
      const v = window.prompt("Language version of " + r.version, r.language_version || "");
      if (v) { await api("PATCH", `/api/libraries/${id}/releases/${enc(r.version)}`, { language_version: v }); library(id); }
    })), button("Delete", sure(`Delete release ${r.version} of ${l.name}?`, async () => { await api("DELETE", `/api/libraries/${id}/releases/${enc(r.version)}`); library(id); }))] : ""]),
  "No release indexed yet."));
  if (l.can_maintain) {
    parts.push(el("h2", {}, "Index a release: archive upload"),
      el("p", {}, "A .zip or .tar.gz of the source tree. An existing release with the same version is replaced as a whole."),
      form([{ name: "version", label: "Version", required: true }, { name: "language_version", label: "Language version (optional)" },
        { name: "file", label: "Archive", type: "file", required: true }], "Upload and index", async (v, f) => {
        const file = f.querySelector("input[type=file]").files[0];
        const q = v.language_version ? "?language_version=" + enc(v.language_version) : "";
        const r = await api("POST", `/api/libraries/${id}/releases/${enc(v.version)}/archive${q}`, file, true);
        const j = await pollJob(r.job, status);
        if (j.status === "done") library(id);
      }));
    parts.push(el("h2", {}, "Index a release: Git"));
    if (l.source_link) {
      parts.push(el("p", {}, `Linked: ${l.source_link.url}. Last fetch: ${when(l.source_link.last_fetch_at) || "never"} ${l.source_link.last_fetch_status || ""}`),
        form([{ name: "ref", label: "Tag, branch or commit", required: true }, { name: "version", label: "Version name (default: from the ref)" }],
          "Fetch and index", async (v) => { const r = await api("POST", `/api/libraries/${id}/fetch`, v); const j = await pollJob(r.job, status); if (j.status === "done") library(id); }));
    }
    if (l.can_manage) {
      parts.push(form([{ name: "url", label: "Repository (https://host/owner/repo)", required: true, value: l.source_link && l.source_link.url },
        { name: "token", label: "Access token (read-only is enough)", type: "password", required: true }],
      l.source_link ? "Replace link" : "Link repository", async (v) => { await api("PUT", `/api/libraries/${id}/source-link`, v); library(id); }),
      l.source_link ? button("Remove link", sure("Remove the repository link and its stored token?", async () => { await api("DELETE", `/api/libraries/${id}/source-link`); library(id); })) : null);
    }
  }
  if (l.can_manage) {
    const g = (await api("GET", `/api/libraries/${id}/grants`)).grants;
    const found = el("div");
    parts.push(el("h2", {}, "Who else may use it"),
      table(["Member", "May", ""], g.map((x) => [x.email, x.level === "maintain" ? "read and index" : "read",
        button("Remove", sure(`Take ${x.email}'s access to ${l.name} away?`, async () => { await api("DELETE", `/api/libraries/${id}/grants/${x.member_id}`); library(id); }))]),
      "Nobody else. A private library is visible only to you."),
      form([{ name: "q", label: "Find member (name or email)", required: true }, { name: "level", label: "May", options: [["read", "read"], ["maintain", "read and index"]] }],
        "Search", async (v) => {
          const ms = (await api("GET", "/api/members?q=" + enc(v.q))).members;
          fill(found, ms.length ? el("ul", {}, ms.map((m) => el("li", {}, m.email + " ", button("Grant " + v.level, act(async () => {
            await api("PUT", `/api/libraries/${id}/grants/${m.id}`, { level: v.level }); library(id);
          }))))) : notice("No member found."));
        }), found,
      el("h2", {}, "Manage"),
      form([{ name: "name", label: "Rename to", value: l.name, required: true }], "Rename", async (v) => { await api("PATCH", "/api/libraries/" + id, v); library(id); }),
      button("Delete library", sure(`Delete the library ${l.name} with all its releases, notes and descriptions? This cannot be undone.`, async () => {
        await api("DELETE", "/api/libraries/" + id); location.hash = "#/libraries";
      }), "danger"));
  }
  page("Library " + l.name, parts);
}

/* ---------------------------------------------------------------- tokens and script approval */
async function tokens() {
  const [t, libs] = await Promise.all([api("GET", "/api/indexing-tokens"), api("GET", "/api/libraries")]);
  const shown = el("div");
  const mine = libs.libraries.filter((l) => l.can_maintain);
  page("Indexing tokens", el("p", {}, "For a script on your machine that sends code to the indexing interface. Set it as CODEATLAS_INDEX_TOKEN in your own shell; never paste it into a conversation with an agent."), shown,
    table(["Label", "Library", "Created", "Expires", "Last used", "State", ""], t.credentials.map((c) => [c.label, c.library || "all I may index", when(c.created_at),
      when(c.expires_at), when(c.last_used_at) || "never", c.active ? "active" : "ended",
      c.active ? button("Revoke", sure("Revoke this token? Scripts using it stop working.", async () => { await api("DELETE", "/api/credentials/" + c.id); tokens(); })) : ""])),
    el("h2", {}, "Create a token"),
    form([{ name: "label", label: "Label" }, { name: "library", label: "For", options: [["", "all libraries I may index"]].concat(mine.map((l) => [String(l.id), l.name])) },
      { name: "days", label: "Valid for days (at most 90)", value: "30" }], "Create", async (v) => {
      const r = await api("POST", "/api/indexing-tokens", { label: v.label, library: v.library ? Number(v.library) : null, days: Number(v.days) || 30 });
      await tokens();
      main().querySelector("h1").after(secretBox("New indexing token", r.secret));
    }));
}
async function device(q) {
  const code = (q.get("code") || "").toUpperCase();
  if (!code) return page("Approve a script", form([{ name: "code", label: "Code shown by the script", required: true }], "Continue", async (v) => { location.hash = "#/device?code=" + enc(v.code); }));
  let d;
  try { d = await api("GET", "/api/device/" + enc(code)); } catch (e) { return page("Approve a script", notice("This code is unknown, already used or expired. Start again in the script.", "error")); }
  const decide = (decision) => act(async () => { await api("POST", "/api/device/" + enc(code), { decision }); page("Approve a script", notice(decision === "approve" ? "Approved. The script continues on its own." : "Refused.")); });
  page("Approve a script", el("p", {}, `A script on a computer asked to sign in as you (${state.me.email}) with the code ${d.user_code}.`),
    el("p", {}, `If you approve, it may ${d.grants} for ${d.lifetime_days} days.`),
    d.library_ok ? null : notice(`You have no library named ${d.library} that you may index into, so this cannot be approved.`, "error"),
    el("p", {}, "Approve only if you started that script yourself just now."),
    d.library_ok ? button("Approve", decide("approve")) : null, button("Refuse", decide("deny")));
}
async function consent(q) {
  const txn = q.get("txn") || "";
  let c;
  try { c = await api("GET", "/api/consent?txn=" + enc(txn)); } catch (e) { return page("Connect an agent", notice("This request is unknown, expired, or not for a project of yours. Start again in the client.", "error")); }
  let pick = null;
  if (!c.project) pick = el("select", {}, c.projects.map((p) => el("option", { value: p.id }, p.name)));
  const decide = (decision) => act(async () => {
    const r = await api("POST", "/api/consent", { txn, decision, project: pick ? Number(pick.value) : undefined });
    location.href = r.redirect;
  });
  page("Connect an agent", el("p", {}, `${c.client_name} wants to use CodeAtlas as you (${state.me.email}).`),
    el("p", {}, "After you approve, you are sent back to: " + c.redirect_host),
    c.project ? el("p", {}, `It will be able to search the libraries of the project ${c.project.name} that you can read, and index code you write into your private working copy of that project.`)
      : (c.projects.length ? el("label", {}, "Project to connect: ", pick) : notice("You have no project yet. Create one first.", "error")),
    el("p", {}, "Approve only if you started this connection yourself in that client."),
    (c.project || c.projects.length) ? button("Approve", decide("approve")) : null, button("Refuse", decide("deny")));
}

/* ---------------------------------------------------------------- projects */
async function projects() {
  await loadProjects();
  page("Projects", el("p", {}, "A project is the set of libraries one agent connection may search."),
    table(["Name", "Language", "Libraries", "Owner"], state.projects.map((p) => [link("#/project/" + p.id, p.name),
      p.language + (p.language_version ? " " + p.language_version : ""), p.libraries.map((l) => l.alias).join(", ") || "none", p.mine ? "you" : p.owner.email])),
    el("h2", {}, "Create a project"),
    form([{ name: "name", label: "Name", required: true }, { name: "language", label: "Language", options: [["java", "Java"], ["csharp", "C#"]] },
      { name: "language_version", label: "Language version (optional, e.g. 17)" }], "Create", async (v) => {
      const p = await api("POST", "/api/projects", v); await loadProjects(); location.hash = "#/project/" + p.id;
    }));
}
async function project(id) {
  const p = await api("GET", "/api/projects/" + id);
  const url = `${state.me.public_url}/p/${p.slug}/mcp`;
  const shown = el("div"), found = el("div");
  const parts = [el("p", {}, `${p.language}${p.language_version ? " " + p.language_version : ""}, owner ${p.mine ? "you" : p.owner.email}` + (p.has_workspace ? ", you have a working copy" : ""))];
  parts.push(el("h2", {}, "Libraries an agent can search here"), table(["Name in this project", "Library", "Pinned release", "For you", ""], p.libraries.map((l) => [
    l.alias, l.available ? link("#/library/" + l.library_id, l.name) : "(not readable by you)", l.pinned_version || "newest fitting", l.available ? "available" : "not available",
    p.mine && l.available ? [button("Change", act(async () => {
      const alias = window.prompt("Name in this project", l.alias); if (alias === null) return;
      const pin = window.prompt("Pinned release (empty: newest fitting the project's language version)", l.pinned_version || ""); if (pin === null) return;
      await api("PUT", `/api/projects/${id}/libraries/${l.library_id}`, { alias, pinned_version: pin }); project(id);
    })), button("Remove", sure(`Remove ${l.alias} from this project?`, async () => { await api("DELETE", `/api/projects/${id}/libraries/${l.library_id}`); project(id); }))] : ""]),
  "No libraries yet: an agent connected to this project finds nothing."));
  if (p.mine) {
    const libs = (await api("GET", "/api/libraries")).libraries.filter((l) => !p.libraries.some((x) => x.library_id === l.id));
    if (libs.length) parts.push(form([{ name: "library", label: "Add library", options: libs.map((l) => [String(l.id), `${l.name} (${l.owner.email})`]) },
      { name: "alias", label: "Name in this project (default: its name)" }, { name: "pinned_version", label: "Pin to release (optional)" }], "Add", async (v) => {
      await api("PUT", `/api/projects/${id}/libraries/${v.library}`, { alias: v.alias, pinned_version: v.pinned_version }); project(id);
    }));
    parts.push(el("h2", {}, "Shared with"), el("p", {}, "Sharing lets a member connect to this project. It gives them no access to libraries: each member only finds what they can read themselves."),
      table(["Member", ""], p.members.map((m) => [m.email, button("Remove", sure(`Remove ${m.email} from this project?`, async () => { await api("DELETE", `/api/projects/${id}/members/${m.id}`); project(id); }))]), "Not shared."),
      form([{ name: "q", label: "Find member (name or email)", required: true }], "Search", async (v) => {
        const ms = (await api("GET", "/api/members?q=" + enc(v.q))).members;
        fill(found, ms.length ? el("ul", {}, ms.map((m) => el("li", {}, m.email + " ", button("Share", act(async () => { await api("PUT", `/api/projects/${id}/members/${m.id}`, {}); project(id); }))))) : notice("No member found."));
      }), found,
      el("h2", {}, "Settings"),
      form([{ name: "name", label: "Name", value: p.name, required: true }, { name: "language", label: "Language", value: p.language, options: [["java", "Java"], ["csharp", "C#"]] },
        { name: "language_version", label: "Language version", value: p.language_version || "" }], "Save", async (v) => { await api("PATCH", "/api/projects/" + id, v); await loadProjects(); project(id); }),
      button("Delete project", sure(`Delete the project ${p.name}? Agent connections to it stop working. Libraries are not deleted.`, async () => { await api("DELETE", "/api/projects/" + id); await loadProjects(); location.hash = "#/projects"; }), "danger"));
  } else {
    parts.push(button("Leave this project", sure("Leave this project? Your connections to it stop working.", async () => { await api("DELETE", `/api/projects/${id}/members/${state.me.id}`); await loadProjects(); location.hash = "#/projects"; })));
  }
  const creds = (await api("GET", `/api/projects/${id}/credentials`)).credentials;
  parts.push(el("h2", {}, "Connect an agent"),
    el("p", {}, "Address of this project's MCP endpoint:"), el("pre", {}, url),
    el("p", {}, "Claude Code, signing in through the browser (recommended):"), el("pre", {}, `claude mcp add --transport http codeatlas ${url}`),
    el("p", {}, "Clients without a browser: create a connection credential below, keep it in the environment variable CODEATLAS_TOKEN and send it as a header:"),
    el("pre", {}, `claude mcp add --transport http codeatlas ${url} --header "Authorization: Bearer \${CODEATLAS_TOKEN}"`),
    el("p", {}, "Optional editor hook (re-indexes and checks every source file the agent writes): download ", link("/static/codeatlas_hook.py", "codeatlas_hook.py"),
      " into the project's .claude folder, set CODEATLAS_TOKEN and CODEATLAS_HOOK_URL, and register it as a PostToolUse command hook. See docs/operations.md."),
    el("pre", {}, `CODEATLAS_HOOK_URL=${state.me.public_url}/hook/v1/p/${p.slug}/file`),
    el("h2", {}, "Connection credentials"), shown,
    table(["Label", "Created", "Expires", "Last used", "State", ""], creds.map((c) => [c.label, when(c.created_at), when(c.expires_at), when(c.last_used_at) || "never", c.active ? "active" : "ended",
      c.active ? button("Revoke", sure("Revoke this credential? Clients using it are disconnected.", async () => { await api("DELETE", "/api/credentials/" + c.id); project(id); })) : ""]), "None."),
    form([{ name: "label", label: "Label" }, { name: "days", label: "Valid for days (at most 365)", value: "90" }], "Create credential", async (v) => {
      const r = await api("POST", `/api/projects/${id}/credentials`, { label: v.label, days: Number(v.days) || 90 });
      await project(id);
      main().querySelector("h1").after(secretBox("New connection credential", r.secret));
    }));
  page("Project " + p.name, parts);
}

/* ---------------------------------------------------------------- explore */
async function browse(q) {
  const sc = await api("GET", withProject("/api/scope"));
  const lib = q.get("library") || (sc.libraries[0] && sc.libraries[0].name) || "";
  const pick = el("select", { on: { change: () => { location.hash = "#/browse?library=" + enc(pick.value); } } },
    sc.libraries.map((l) => el("option", { value: l.name, selected: l.name === lib }, `${l.name} (${l.versions.map((v) => v.version).join(", ") || "nothing indexed"})`)));
  if (!lib) return page("Browse", notice(state.project ? "This project has no libraries you can read." : "You can read no library yet."));
  const t = await api("GET", withProject("/api/tree?library=" + enc(lib)));
  page("Browse", el("label", {}, "Library: ", pick), t.packages.length ? t.packages.map((p) => el("details", {}, el("summary", {}, `${p.package || "(default package)"} (${p.types.length}), ${p.library}`),
    el("ul", {}, p.types.map((x) => el("li", {}, link("#/entry?fqn=" + enc(x.fqn) + "&library=" + enc(lib), x.name), ` ${x.kind}, ${x.members} members` + (x.deprecated ? ", deprecated" : "")))))) : notice("Nothing indexed in this library."));
}
function overload(o) {
  return el("section", {}, el("h3", {}, o.signature), el("p", {}, `${o.library} ${o.location || ""}`),
    o.deprecated ? notice("Deprecated: " + o.deprecated, "error") : null, o.doc ? el("p", {}, o.doc) : null,
    o.summary ? el("p", { class: "hint" }, "Description (written by an agent, a hint): " + o.summary) : null,
    o.source ? el("pre", {}, o.source) : null,
    (o.usage_examples || []).length ? [el("h4", {}, "Used like this"), el("ul", {}, o.usage_examples.map((u) => el("li", {}, el("code", {}, u.snippet || JSON.stringify(u)), " ", u.file ? `${u.file}:${u.line}` : "")))] : null);
}
async function entry(q) {
  const fqn = q.get("fqn") || "", lib = q.get("library") || "";
  const libs = lib ? "&libraries=" + enc(lib) : "";
  const e = await api("GET", withProject("/api/entry?fqn=" + enc(fqn) + libs));
  if (e.error) return page(fqn, notice(e.error, "error"));
  const notes = await api("GET", withProject("/api/notes?fqn=" + enc(e.fqn || fqn) + (lib ? "&library=" + enc(lib.split("@")[0]) : "")));
  const body = [];
  if (e.overloads) body.push(e.overloads.map(overload));
  else {
    body.push(el("p", {}, `${e.kind} in ${e.library || ""}`), e.doc ? el("p", {}, e.doc) : null);
    for (const group of ["constructors", "static_methods", "instance_methods", "fields", "nested_types", "known_subtypes"]) {
      const items = e[group] || [];
      if (items.length) body.push(el("h3", {}, group.replace("_", " ")), el("ul", {}, items.map((m) => {
        const text = typeof m === "string" ? m : (m.signature || m.fqn || JSON.stringify(m));
        const target = typeof m === "string" ? null : m.fqn;
        return el("li", {}, target ? link("#/entry?fqn=" + enc(target) + "&library=" + enc(lib), text) : text);
      })));
    }
  }
  body.push(el("h2", {}, "Notes"), notes.error ? notice(notes.error) : table(["Note", "By", "Applies to", "When", ""], notes.notes.map((n) => [n.text, n.author, n.versions, when(n.created_at),
    n.mine ? button("Delete", sure("Delete this note?", async () => { await api("DELETE", "/api/notes/" + n.id); entry(q); })) : ""]), "No notes."),
  form([{ name: "text", label: "Add a note (a hint for people and agents; not a fact about the code)", type: "textarea", rows: 3 }, { name: "versions", label: "Applies to versions", value: "*" }], "Add note", async (v) => {
    const r = await api("POST", "/api/notes", { fqn: e.fqn || fqn, text: v.text, versions: v.versions, library: lib.split("@")[0], project: state.project || undefined });
    if (r.error) throw new Error(r.error);
    entry(q);
  }), link("#/versions?fqn=" + enc(e.fqn || fqn), "History of this name across releases"));
  page(e.fqn || fqn, body);
}
async function search() {
  const out = el("div");
  page("Search", el("p", {}, "The same search an agent uses, in " + (state.project ? "the selected project's scope." : "everything you can read.")),
    form([{ name: "query", label: "What it should do" }, { name: "code", label: "Sketch of the method you expect (optional)", type: "textarea", rows: 3 },
      { name: "signature", label: "Signature shape (optional), e.g. (String, int) -> boolean" }, { name: "kind", label: "Kind", options: [["", "any"], ["method", "method"], ["type", "type"], ["field", "field"], ["constructor", "constructor"]] },
      { name: "libraries", label: "Only these libraries (comma separated, optional)" }], "Search", async (v) => {
      const r = await api("POST", "/api/search", Object.assign({}, v, { project: state.project || undefined, limit: 20 }));
      if (r.error) return fill(out, notice(r.error, "error"));
      fill(out, r.nothing_similar ? notice("Nothing similar: even the best result is a weak match.") : null,
        table(["#", "Entry", "Match", "Similarity", "Library", "Why it ranks here"], r.results.map((x, i) => [i + 1,
          [link("#/entry?fqn=" + enc(x.fqn) + "&library=" + enc(x.library), x.signature), el("br"), el("small", {}, x.fqn + (x.summary ? ": " + x.summary : x.doc ? ": " + x.doc : ""))],
          x.match || "", x.similarity == null ? "" : x.similarity, x.library + (x.requires_newer_language ? " (needs a newer language)" : ""),
          el("small", {}, r.explain[i] ? "ranks " + JSON.stringify(r.explain[i].ranks) + " factors " + JSON.stringify(r.explain[i].factors) : "")]), "No results."));
    }), out);
}
async function check() {
  const out = el("div");
  page("Check code", el("p", {}, "Checks Java code against " + (state.project ? "the selected project's libraries." : "every library you can read.")),
    form([{ name: "code", label: "Code", type: "textarea", rows: 16 }], "Check", async (v) => {
      const r = await api("POST", "/api/check", { code: v.code, project: state.project || undefined });
      if (r.error) return fill(out, notice(r.error, "error"));
      const list = (items) => el("ul", {}, items.map((p) => el("li", {}, `line ${p.line}: ${p.problem}` + (p.did_you_mean ? ` (did you mean ${[].concat(p.did_you_mean).join(", ")})` : ""))));
      fill(out, el("p", {}, `Verdict: ${r.verdict || (r.checked === false ? "not checked (" + (r.note || "language not supported") + ")" : "")}; scope: ${(r.scope || []).join(", ")}`),
        (r.problems || []).length ? [el("h3", {}, "Problems"), list(r.problems)] : null, (r.warnings || []).length ? [el("h3", {}, "Warnings"), list(r.warnings)] : null);
    }), out);
}
async function versions(q) {
  const out = el("div");
  const showHistory = act(async (fqn) => {
    const r = await api("GET", withProject("/api/history?fqn=" + enc(fqn)));
    fill(out, r.error ? notice(r.error, "error") : table(["Library", "Signature", "In versions", "Deprecated"], r.history.map((h) => [h.library, h.signature, [].concat(h.versions || h.in_versions || []).join(", "), h.deprecated || ""]), "Not found in any release you can read."));
  });
  page("Versions", el("h2", {}, "What changed between two releases"),
    form([{ name: "library", label: "Library", required: true }, { name: "from", label: "From version", required: true }, { name: "to", label: "To version", required: true }], "Compare", async (v) => {
      const r = await api("GET", withProject(`/api/diff?library=${enc(v.library)}&from=${enc(v.from)}&to=${enc(v.to)}`));
      if (r.error) return fill(out, notice(r.error, "error"));
      const sec = (title, items, f) => (items && items.length ? [el("h3", {}, `${title} (${items.length})`), el("ul", {}, items.map((x) => el("li", {}, f ? f(x) : x)))] : null);
      fill(out, el("p", {}, JSON.stringify(r.summary)), sec("Removed", r.removed), sec("Added", r.added), sec("Newly deprecated", r.newly_deprecated, (x) => `${x.fqn}: ${x.reason}`),
        sec("Changed", r.changed, (x) => `${x.fqn}: ${x.changed.join(", ")}` + (x.from ? ` (${x.from} -> ${x.to})` : "")));
    }),
    el("h2", {}, "History of one name"), form([{ name: "fqn", label: "Full name, e.g. com.pkg.Type#method", value: q.get("fqn") || "", required: true }], "Show", async (v) => showHistory(v.fqn)), out);
  if (q.get("fqn")) showHistory(q.get("fqn"));
}
async function requests() {
  const r = (await api("GET", "/api/requests?limit=200")).requests;
  page("My requests", el("p", {}, "What you and your agents asked, newest first. Only you see this."),
    table(["When", "Via", "Project", "Tool", "Query", "Outcome", "Best", "ms"], r.map((x) => [when(x.ts), x.channel, x.project || "", x.tool, x.query || "", x.error || x.verdict || "", x.best_similarity == null ? "" : x.best_similarity, x.ms])));
}

/* ---------------------------------------------------------------- administration */
async function adminMembers() {
  const [al, ms, libs] = await Promise.all([api("GET", "/api/admin/allowlist"), api("GET", "/api/admin/members"), api("GET", "/api/admin/libraries")]);
  page("Members",
    el("h2", {}, "Allow-list"), el("p", {}, "Only people with a listed, Google-verified email can sign in. Removing an entry signs the person out and ends all their credentials at once."),
    table(["Email", "Note", "Signed in", ""], al.allowlist.map((a) => [a.email, a.note, a.signed_in ? "yes" : "not yet",
      a.configured ? "set in the configuration" : button("Remove", sure(`Remove ${a.email}? They are signed out and their credentials end. Their libraries are kept.`, async () => { await api("DELETE", "/api/admin/allowlist?email=" + enc(a.email)); adminMembers(); }))])),
    form([{ name: "email", label: "Email", type: "email", required: true }, { name: "note", label: "Note" }], "Allow", async (v) => { await api("POST", "/api/admin/allowlist", v); adminMembers(); }),
    el("h2", {}, "Members"),
    table(["Email", "Name", "Role", "Last sign-in", ""], ms.members.map((m) => [m.email, m.name, m.role, when(m.last_login_at),
      [button(m.role === "admin" ? "Make member" : "Make administrator", sure(`Change the role of ${m.email}?`, async () => { await api("PATCH", "/api/admin/members/" + m.id, { role: m.role === "admin" ? "member" : "admin" }); adminMembers(); })),
        button("Remove", sure(`Remove ${m.email}? Sessions, credentials and working copies are deleted; libraries and projects are kept.`, async () => { await api("PATCH", "/api/admin/members/" + m.id, { status: "removed" }); adminMembers(); }))]])),
    el("h2", {}, "Libraries"), el("p", {}, "Names and owners only: an administrator does not see into private libraries."),
    table(["Name", "Owner", "Visibility", "Releases", ""], libs.libraries.map((l) => [l.name, l.owner_email + (l.owner_status === "removed" ? " (removed)" : ""), l.visibility, l.releases,
      [button(l.visibility === "global" ? "Make private" : "Make global", sure(l.visibility === "global" ? `Make ${l.name} private? Only its owner and granted members keep access.` : `Make ${l.name} readable by every member?`, async () => {
        await api("POST", `/api/admin/libraries/${l.id}/visibility`, { visibility: l.visibility === "global" ? "private" : "global" }); adminMembers();
      })), button("Change owner", act(async () => {
        const email = window.prompt("Email of the new owner"); if (!email) return;
        const m = ms.members.find((x) => x.email.toLowerCase() === email.toLowerCase()); if (!m) throw new Error("no member with that email");
        await api("POST", `/api/admin/libraries/${l.id}/owner`, { member: m.id }); adminMembers();
      }))]])));
}
async function adminHosts() {
  const h = (await api("GET", "/api/admin/source-hosts")).source_hosts;
  page("Source hosts", el("p", {}, "Git hosts the server may fetch repositories from. Nothing else is ever contacted, apart from Google for sign-in."),
    table(["Host", "Platform", "Internal network", ""], h.map((x) => [x.host, x.platform, x.internal ? "yes" : "no", button("Remove", sure(`Remove ${x.host}? Libraries linked to it can no longer be fetched.`, async () => { await api("DELETE", "/api/admin/source-hosts?host=" + enc(x.host)); adminHosts(); }))])),
    form([{ name: "host", label: "Host, e.g. github.com", required: true }, { name: "platform", label: "Platform", options: [["github", "GitHub"], ["gitlab", "GitLab"], ["gitea", "Gitea / Forgejo"]] },
      { name: "internal", label: "On the internal network (allows private addresses)", options: [["", "no"], ["1", "yes"]] }], "Permit", async (v) => {
      await api("POST", "/api/admin/source-hosts", { host: v.host, platform: v.platform, internal: v.internal === "1" }); adminHosts();
    }));
}
async function adminAudit(q) {
  const qs = ["action", "actor", "outcome"].filter((k) => q.get(k)).map((k) => `${k}=${enc(q.get(k))}`).join("&");
  const ev = (await api("GET", "/api/admin/audit?limit=300" + (qs ? "&" + qs : ""))).events;
  page("Audit log", form([{ name: "action", label: "Action starts with", value: q.get("action") || "" }, { name: "actor", label: "Actor contains", value: q.get("actor") || "" },
    { name: "outcome", label: "Outcome", value: q.get("outcome") || "", options: [["", "any"], ["ok", "ok"], ["denied", "denied"], ["failed", "failed"]] }], "Filter", async (v) => {
    location.hash = "#/admin/audit?" + Object.entries(v).filter((x) => x[1]).map((x) => `${x[0]}=${enc(x[1])}`).join("&");
  }), table(["When", "Actor", "Action", "Target", "Outcome", "From", "Detail"], ev.map((e) => [when(e.ts), e.actor_label, e.action, `${e.target_type} ${e.target}`, e.outcome, e.remote_addr, JSON.stringify(e.detail)])));
}
async function adminUsage() {
  const [u, ev] = await Promise.all([api("GET", "/api/admin/usage?days=7"), api("GET", "/api/admin/evals")]);
  const out = el("pre");
  page("Usage and evals", el("p", {}, `Last ${u.days} days. ` + Object.entries(u.totals).map((x) => `${x[1]} ${x[0]}`).join(", ")),
    table(["Member", "Requests", "Searches", "Nothing similar", "Errors", "Average ms", "Last"], u.members.map((m) => [m.email, m.requests, m.searches, m.nothing_similar, m.errors, m.avg_ms, when(m.last_at)]), "No requests in this period."),
    table(["Tool", "Via", "Requests", "Average ms", "Slowest ms"], u.tools.map((t) => [t.tool, t.channel, t.requests, t.avg_ms, t.max_ms]), ""),
    el("h2", {}, "Search quality checks"), el("p", {}, "Fixed questions with known answers. A suite runs inside the project selected at the top, where the libraries it names must exist under those names."),
    table(["Suite", "Type", "Libraries", "Questions", ""], ev.suites.map((s) => [s.title, s.type, (s.libraries || []).join(", "), s.requests, button("Run", act(async () => {
      if (!state.project) throw new Error("select a project at the top first");
      out.textContent = "running...";
      const r = await api("POST", "/api/admin/evals/run", { suite: s.id, project: Number(state.project) });
      out.textContent = JSON.stringify(r.metrics || r.summary, null, 2) + `\n${r.seconds}s`;
    }))])), out);
}
async function adminImport() {
  const status = el("p", { class: "notice" });
  page("Import and backup", el("h2", {}, "Import a proof-of-concept index"), el("p", {}, "Upload the old atlas.db. Its libraries, releases, descriptions and notes are re-indexed here as private libraries owned by you."),
    form([{ name: "file", label: "atlas.db", type: "file", required: true }], "Import", async (v, f) => {
      const r = await api("POST", "/api/admin/import", f.querySelector("input[type=file]").files[0], true); await pollJob(r.job, status);
    }), status,
    el("h2", {}, "Backup and restore"), el("p", {}, "Run on the server, in the container:"),
    el("pre", {}, "python -m atlas backup /data/backup-YYYY-MM-DD.db\npython -m atlas restore /data/backup-YYYY-MM-DD.db   (into an empty data directory)"));
}

/* ---------------------------------------------------------------- router */
const routes = [[/^#\/libraries$/, libraries], [/^#\/library\/(\d+)$/, library], [/^#\/projects$/, projects], [/^#\/project\/(\d+)$/, project],
  [/^#\/tokens$/, tokens], [/^#\/device$/, device], [/^#\/consent$/, consent], [/^#\/browse$/, browse], [/^#\/entry$/, entry], [/^#\/search$/, search],
  [/^#\/check$/, check], [/^#\/versions$/, versions], [/^#\/requests$/, requests], [/^#\/admin\/members$/, adminMembers], [/^#\/admin\/hosts$/, adminHosts],
  [/^#\/admin\/audit$/, adminAudit], [/^#\/admin\/usage$/, adminUsage], [/^#\/admin\/import$/, adminImport]];
async function route() {
  if (!state.me) return;
  const [path, query] = (location.hash || "#/libraries").split("?");
  const q = new URLSearchParams(query || "");
  for (const [re, fn] of routes) {
    const m = path.match(re);
    if (m) { fill(main(), el("p", {}, "Loading…")); try { await fn(m[1] ? m[1] : q, q); } catch (e) { page("Not available", notice(e.message, "error")); } return; }
  }
  location.hash = "#/libraries";
}
async function start() {
  try {
    const me = await api("GET", "/api/me");
    state.me = Object.assign({}, me.member, { public_url: me.public_url });
    state.csrf = me.csrf;
  } catch (e) { return; }
  renderNav();
  await loadProjects();
  if (state.project && !state.projects.some((p) => String(p.id) === state.project)) { state.project = ""; sessionStorage.removeItem("project"); renderNav(); }
  window.addEventListener("hashchange", route);
  route();
}
start();
