/* Projects and Project detail (docs/gui-spec.md). */
import { el, fill, button, linkButton, link, form, formDialog, table, tabs, emptyState, tag, badge, strong, accent, mono, muted, p, help,
  consequence, sure, act, toast, panel, when, status, copyBlock, secretBox, field } from "./ui.js";
import { state, api, page, enc, hrefWith, loadProjects, underHead } from "./core.js";

const LANG = { java: "Java", csharp: "C#" };
const LANGS = [["java", "Java"], ["csharp", "C#"]];
const langOf = (x) => (LANG[x.language] || x.language) + (x.language_version ? " " + x.language_version : "");

function newProject() {
  return formDialog("New project", help("A project is the set of libraries one agent connection may search."),
    [{ name: "name", label: "Name", required: true }, { name: "language", label: "Language", options: LANGS },
      { name: "language_version", label: "Language version (optional)", help: "For example 17. Decides which release is the newest fitting one." }], "Create project",
    async (v) => { const x = await api("POST", "/api/projects", v); await loadProjects(); location.hash = "#/project/" + x.id; }, { icon: "plus" });
}

export async function projects() {
  await loadProjects();
  page({ title: "Projects", lead: "A project is the set of libraries one agent connection may search.",
    action: button("plus", "New project", act(newProject), { variant: "primary" }) },
  table(["Name", "Language", "Libraries", "Owner"], state.projects.map((x) => [el("strong", {}, link("#/project/" + x.id, x.name)), langOf(x),
    x.libraries.length ? x.libraries.map((l) => [el("span", { class: "tag mono" }, l.alias), " "]) : muted("none"), x.mine ? "you" : x.owner.email]),
  { empty: emptyState("No projects yet. Create one, add libraries, then connect an agent.", button("plus", "New project", act(newProject))) }));
}

/** Release picker: "newest fitting" or one of the library's releases. */
const pinOptions = (lib) => [["", "newest fitting"]].concat(((lib && lib.releases) || []).map((r) => [r.version, r.version]));

export async function project(id, q) {
  const x = await api("GET", "/api/projects/" + id);
  const again = () => project(id, q);
  const url = `${state.me.public_url}/p/${x.slug}/mcp`;
  const items = [{ id: "libraries", icon: "library", label: "Libraries" }];
  if (x.mine) items.push({ id: "sharing", icon: "users", label: "Sharing" });
  items.push({ id: "connect", icon: "bot", label: "Connect an agent" });
  if (x.mine) items.push({ id: "settings", icon: "settings", label: "Settings" });
  const tab = items.some((t) => t.id === q.get("tab")) ? q.get("tab") : "libraries";
  let body, secret = null;

  if (tab === "libraries") {
    const all = x.mine ? (await api("GET", "/api/libraries")).libraries : [];
    const byId = new Map(all.map((l) => [l.id, l]));
    const addable = all.filter((l) => !x.libraries.some((y) => y.library_id === l.id));
    const pinField = (lib, value) => {
      const opts = pinOptions(lib);
      if (value && !opts.some((o) => o[0] === value)) opts.push([value, value]);
      return { name: "pinned_version", label: "Release", options: opts, value: value || "", help: "Newest fitting: the newest release that fits the project's language version." };
    };
    const addForm = () => {
      const holder = el("div");
      const draw = (libId) => fill(holder, field(pinField(byId.get(Number(libId)), "")));
      const f = form([{ name: "library", label: "Library", options: addable.map((l) => [String(l.id), `${l.name} (${l.owner.email})`]), on: { change: (ev) => draw(ev.target.value) } },
        { name: "alias", label: "Name in this project (optional)", help: "Default: the library's name." }, holder], "Add library",
      async (v) => { await api("PUT", `/api/projects/${id}/libraries/${v.library}`, { alias: v.alias, pinned_version: v.pinned_version }); toast("Library added."); again(); }, { inline: true, icon: "plus", variant: "" });
      draw(addable[0].id);
      return f;
    };
    body = [table(["Name in this project", "Library", "Release", "For you", { actions: true }], x.libraries.map((l) => [
      el("strong", { class: "mono" }, l.alias), l.available ? link("#/library/" + l.library_id, l.name) : muted("not readable by you"),
      l.pinned_version ? mono(l.pinned_version) : muted("newest fitting"), l.available ? badge("available", "success") : badge("not available", "warning"),
      x.mine && l.available ? [button("pencil", "Change", act(() => formDialog("Change library in project", p(strong(l.name), " in ", strong(x.name), "."),
        [{ name: "alias", label: "Name in this project", value: l.alias, required: true, mono: true }, pinField(byId.get(l.library_id), l.pinned_version)], "Save",
        async (v) => { await api("PUT", `/api/projects/${id}/libraries/${l.library_id}`, { alias: v.alias, pinned_version: v.pinned_version }); again(); })), { small: true }),
      button("ban", "Remove", sure("Remove library from project", p("Remove ", strong(l.alias), " from ", strong(x.name), "? ", consequence("warning", "Agents connected to this project no longer find it.")), "Remove",
        async () => { await api("DELETE", `/api/projects/${id}/libraries/${l.library_id}`); toast("Library removed."); again(); }, { icon: "ban" }), { small: true, variant: "danger" })] : null]),
    { empty: emptyState(["No libraries yet: ", strong("an agent connected to this project finds nothing"), "."]) }),
    x.mine ? panel("Add a library", addable.length ? addForm() : help("Every library you can read is already in this project.")) : null];
  }

  if (tab === "sharing") {
    const found = el("div", { class: "found" });
    body = [help("Sharing lets a member connect to this project. ", strong("It gives them no access to libraries"), ": each member only finds what they can read themselves."),
      table(["Member", { actions: true }], x.members.map((m) => [strong(m.email), button("ban", "Remove", sure("Remove member from project",
        p("Remove ", strong(m.email), " from ", strong(x.name), "? ", consequence("warning", "Their connections to it stop working.")), "Remove",
        async () => { await api("DELETE", `/api/projects/${id}/members/${m.id}`); toast("Member removed."); again(); }, { icon: "ban" }), { small: true, variant: "danger" })]),
      { empty: emptyState("Not shared with anyone.") }),
      panel("Share with a member", form([{ name: "q", label: "Find member by name or email", required: true, help: "At least two characters." }], "Search", async (v) => {
        const ms = (await api("GET", "/api/members?q=" + enc(v.q))).members;
        fill(found, ms.length ? table(["Member", { actions: true }], ms.map((m) => [strong(m.email), button("plus", "Share", act(async () => {
          await api("PUT", `/api/projects/${id}/members/${m.id}`, {}); toast("Project shared."); again();
        }), { small: true })])) : status("info", "No member found."));
      }, { inline: true, icon: "search", variant: "" }), found)];
  }

  if (tab === "connect") {
    const creds = (await api("GET", `/api/projects/${id}/credentials`)).credentials;
    const newCred = () => formDialog("New connection credential", help("For clients that cannot sign in through the browser."),
      [{ name: "label", label: "Label", help: "So you recognise it later, for example the machine's name." }, { name: "days", label: "Valid for days", value: "90", help: "At most 365." }], "Create credential",
      async (v) => { secret = (await api("POST", `/api/projects/${id}/credentials`, { label: v.label, days: Number(v.days) || 90 })).secret; }, { icon: "plus" });
    body = [panel("Address of this project", help("The project's MCP endpoint."), copyBlock(url)),
      panel("1. Sign in through the browser (recommended)", help("Claude Code opens the browser; you approve the connection there."), copyBlock(`claude mcp add --transport http codeatlas ${url}`)),
      panel("2. With a credential from an environment variable", help("For clients without a browser: create a connection credential below, keep it in ", mono("CODEATLAS_TOKEN"), " and send it as a header."),
        copyBlock(`claude mcp add --transport http codeatlas ${url} --header "Authorization: Bearer \${CODEATLAS_TOKEN}"`)),
      panel("3. Optional editor hook", help("Re-indexes and checks every source file the agent writes. Put the script into the project's ", mono(".claude"), " folder, set ", mono("CODEATLAS_TOKEN"), " and ", mono("CODEATLAS_HOOK_URL"),
        ", and register it in ", mono(".claude/settings.json"), " as a PostToolUse command hook for Write, Edit and MultiEdit that runs ", mono("python .claude/codeatlas_hook.py"), "."),
      copyBlock(`CODEATLAS_HOOK_URL=${state.me.public_url}/hook/v1/p/${x.slug}/file`),
      linkButton("download", "Download codeatlas_hook.py", "/static/codeatlas_hook.py", { attrs: { download: "codeatlas_hook.py" } })),
      panel("Your connection credentials",
        table(["Label", "Created", "Expires", "Last used", "State", { actions: true }], creds.map((c) => [strong(c.label || "(no label)"), when(c.created_at), when(c.expires_at), when(c.last_used_at) || "never",
          c.active ? badge("active", "success") : badge("ended", "neutral"),
          c.active ? button("ban", "Revoke", sure("Revoke credential", p("Revoke ", strong(c.label || "this credential"), "? ", consequence("danger", "Clients using it are disconnected immediately.")), "Revoke",
            async () => { await api("DELETE", "/api/credentials/" + c.id); toast("Credential revoked."); again(); }, { icon: "ban" }), { small: true, variant: "danger" }) : null]),
        { empty: emptyState("No credentials. You only need one for clients that cannot sign in through the browser.") }),
        button("plus", "New credential", act(async () => { if (await newCred()) { const s = secret; await again(); underHead(secretBox("New connection credential", s)); } })))];
  }

  if (tab === "settings") {
    body = [panel("Project settings", form([{ name: "name", label: "Name", value: x.name, required: true }, { name: "language", label: "Language", value: x.language, options: LANGS },
      { name: "language_version", label: "Language version", value: x.language_version || "" }], "Save", async (v) => { await api("PATCH", "/api/projects/" + id, v); await loadProjects(); toast("Project saved."); again(); }, { variant: "" })),
    panel("Delete", p("Libraries are not deleted with the project."), button("trash-2", "Delete project", sure("Delete project",
      p("Delete the project ", strong(x.name), "? ", consequence("danger", "Agent connections to it stop working.")), "Delete project",
      async () => { await api("DELETE", "/api/projects/" + id); await loadProjects(); location.hash = "#/projects"; }, { icon: "trash-2" }), { variant: "danger" }))];
  }

  page({ title: x.name, crumbs: [["#/projects", "Projects"]],
    lead: [tag(langOf(x)), " Owner ", strong(x.mine ? "you" : x.owner.email), x.has_workspace ? [" · ", accent("you have a working copy")] : null],
    action: x.mine ? null : button("log-out", "Leave project", sure("Leave project", p("Leave ", strong(x.name), "? ", consequence("warning", "Your connections to it stop working.")), "Leave project",
      async () => { await api("DELETE", `/api/projects/${id}/members/${state.me.id}`); await loadProjects(); location.hash = "#/projects"; }, { icon: "log-out" }), { variant: "danger" }) },
  tabs(items, tab, (t) => hrefWith("tab", t === "libraries" ? null : t)), body);
}
