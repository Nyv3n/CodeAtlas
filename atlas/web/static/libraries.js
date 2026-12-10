/* Libraries and Library detail (docs/gui-spec.md). */
import { el, fill, icon, button, linkButton, form, formDialog, table, tabs, card, cardGrid, emptyState, tag, badge, strong, accent, mono, muted, p, help,
  consequence, sure, act, toast, panel, when, field, status } from "./ui.js";
import { api, page, enc, pollJob, hrefWith, hooks } from "./core.js";

const jobLines = new Map();

const LANG = { java: "Java", csharp: "C#" };
const LANGS = [["java", "Java"], ["csharp", "C#"]];
const ACCESS = { owner: "owner", maintain: "read and index", read: "read", global: "global" };

function newLibrary() {
  return formDialog("New library", help("You become its owner. It starts private: only you can read it."),
    [{ name: "name", label: "Name", required: true, mono: true, help: "Letters, digits, dot, underscore and hyphen. Unique across the service." },
      { name: "language", label: "Language", options: LANGS }], "Create library",
    async (v) => { const l = await api("POST", "/api/libraries", v); location.hash = "#/library/" + l.id; }, { icon: "plus" });
}

export async function libraries() {
  const libs = (await api("GET", "/api/libraries")).libraries;
  const create = button("plus", "New library", act(newLibrary), { variant: "primary" });
  const grid = el("div");
  const draw = (needle) => {
    const n = needle.trim().toLowerCase();
    const shown = libs.filter((l) => !n || l.name.toLowerCase().includes(n) || l.owner.email.toLowerCase().includes(n));
    fill(grid, shown.length ? cardGrid(shown.map((l) => card({
      href: "#/library/" + l.id, name: l.name, sub: [LANG[l.language] || l.language, " · ", l.owner.email],
      badges: l.releases.length ? [l.releases.slice(0, 4).map((r) => el("span", { class: "tag mono" }, r.version)), l.releases.length > 4 ? muted(`+${l.releases.length - 4} more`) : null]
        : muted("No release yet"),
      footer: [tag(l.visibility), tag("your access: " + (ACCESS[l.access] || l.access))] })))
      : emptyState(["No library matches ", strong(needle), "."]));
  };
  page({ title: "Libraries", lead: ["Every library you can read: ", strong(String(libs.length)), "."], action: create },
    libs.length ? [form([{ name: "q", label: "Filter by name or owner", on: { input: (ev) => draw(ev.target.value) } }], "Filter", async (v) => draw(v.q), { inline: true, icon: "list-filter", variant: "" }), grid]
      : emptyState("No libraries yet. Create one, then index a release into it.", button("plus", "New library", act(newLibrary))));
  if (libs.length) draw("");
}

export async function library(id, q) {
  const l = await api("GET", "/api/libraries/" + id);
  const again = () => library(id, q);
  if (!jobLines.has(id)) jobLines.set(id, el("div", { class: "job-line" }));
  const jobLine = jobLines.get(id);   // one node per library, so a running job keeps reporting across tabs and re-renders
  const items = [{ id: "releases", icon: "tag", label: "Releases" }];
  if (l.can_maintain) items.push({ id: "index", icon: "upload", label: "Index a release" });
  if (l.can_manage) items.push({ id: "access", icon: "users", label: "Access" }, { id: "manage", icon: "settings", label: "Manage" });
  const tab = items.some((t) => t.id === q.get("tab")) ? q.get("tab") : "releases";
  const runJob = async (r) => {
    const j = await pollJob(r.job, jobLine);
    if (j.status === "done" && location.hash.split("?")[0] === "#/library/" + id) hooks.rerender();
  };
  let body;

  if (tab === "releases") {
    body = table(["Version", { label: "Entries", num: true }, "Language version", "Came in by", "Indexed", { actions: true }], l.releases.map((r) => [
      el("strong", { class: "mono" }, r.version), r.entries,
      [r.language_version || "unknown", r.language_version_source ? muted(` (${r.language_version_source})`) : null],
      [r.channel, r.source_ref ? [" ", mono(r.source_ref)] : null], when(r.indexed_at),
      l.can_maintain ? [button("pencil", "Set language version", act(() => formDialog("Set language version", p("Release ", el("strong", { class: "mono" }, r.version), " of ", strong(l.name), "."),
        [{ name: "language_version", label: "Language version", value: r.language_version || "", required: true, help: "For example 17. Marked as set by hand." }], "Save",
        async (v) => { await api("PATCH", `/api/libraries/${id}/releases/${enc(r.version)}`, { language_version: v.language_version }); again(); })), { small: true }),
      button("trash-2", "Delete", sure("Delete release", p("Delete release ", el("strong", { class: "mono" }, r.version), " of ", strong(l.name), "? ", consequence("danger", "Its entries are removed from search.")), "Delete release",
        async () => { await api("DELETE", `/api/libraries/${id}/releases/${enc(r.version)}`); toast("Release deleted."); again(); }, { icon: "trash-2" }), { small: true, variant: "danger" })] : null]),
    { empty: emptyState("No release indexed yet.", l.can_maintain ? linkButton("upload", "Index a release", hrefWith("tab", "index")) : null) });
  }

  if (tab === "index") {
    const upload = panel("Archive upload", help("A .zip or .tar.gz of the source tree. ", strong("An existing release with the same version is replaced as a whole.")),
      form([{ name: "version", label: "Version", required: true, mono: true }, { name: "language_version", label: "Language version (optional)" },
        { name: "file", label: "Archive", type: "file", required: true }], "Upload and index", async (v, f) => {
        const file = f.querySelector("input[type=file]").files[0];
        const qs = v.language_version ? "?language_version=" + enc(v.language_version) : "";
        await runJob(await api("POST", `/api/libraries/${id}/releases/${enc(v.version)}/archive${qs}`, file, true));
      }, { icon: "upload" }));
    const git = panel("Git repository");
    if (l.source_link) {
      git.append(p("Linked to ", el("strong", { class: "mono" }, l.source_link.url), ". Last fetch: ",
        l.source_link.last_fetch_at ? [when(l.source_link.last_fetch_at), " ", l.source_link.last_fetch_status ? badge(l.source_link.last_fetch_status, l.source_link.last_fetch_status === "ok" || l.source_link.last_fetch_status === "done" ? "success" : "neutral") : null] : "never", "."),
        form([{ name: "ref", label: "Tag, branch or commit", required: true, mono: true }, { name: "version", label: "Version name (optional)", help: "Default: derived from the ref, a leading v dropped." }],
          "Fetch and index", async (v) => { await runJob(await api("POST", `/api/libraries/${id}/fetch`, v)); }, { icon: "download" }));
    } else git.append(help(l.can_manage ? "Not linked yet. Link a repository to fetch releases from it." : "No repository is linked. The owner can link one."));
    if (l.can_manage) {
      git.append(el("h3", {}, l.source_link ? "Replace the link" : "Link a repository"),
        form([{ name: "url", label: "Repository address", required: true, value: l.source_link && l.source_link.url, placeholder: "https://host/owner/repo", help: "The host must be permitted by an administrator." },
          { name: "token", label: "Access token", type: "password", required: true, help: "Read-only is enough. It is stored encrypted and never shown again." }],
        l.source_link ? "Replace link" : "Link repository", async (v) => { await api("PUT", `/api/libraries/${id}/source-link`, v); toast("Repository linked."); again(); },
        { icon: "link", variant: l.source_link ? "" : "primary", extra: l.source_link ? button("ban", "Remove link", sure("Remove repository link", p("Remove the link to ", el("strong", { class: "mono" }, l.source_link.url), "? ", consequence("warning", "The stored token is deleted.")), "Remove link",
          async () => { await api("DELETE", `/api/libraries/${id}/source-link`); toast("Link removed."); again(); }, { icon: "ban" }), { variant: "danger" }) : null }));
    }
    body = [upload, git];
  }

  if (tab === "access") {
    const g = (await api("GET", `/api/libraries/${id}/grants`)).grants;
    const found = el("div", { class: "found" });
    body = [panel("Who else may use it", table(["Member", "May", { actions: true }], g.map((x) => [strong(x.email), x.level === "maintain" ? "read and index" : "read",
      button("ban", "Remove", sure("Remove access", p("Take ", strong(x.email), "'s access to ", strong(l.name), " away? ", consequence("warning", "They can no longer read it.")), "Remove access",
        async () => { await api("DELETE", `/api/libraries/${id}/grants/${x.member_id}`); toast("Access removed."); again(); }, { icon: "ban" }), { small: true, variant: "danger" })]),
    { empty: emptyState(l.visibility === "global" ? "No individual grants. This library is global: every member can read it." : "Nobody else. A private library is visible only to you.") })),
    panel("Give a member access", help("To change a member's level, grant again with the other level."),
      form([{ name: "q", label: "Find member by name or email", required: true, help: "At least two characters." }, { name: "level", label: "May", options: [["read", "read"], ["maintain", "read and index"]] }],
        "Search", async (v) => {
          const ms = (await api("GET", "/api/members?q=" + enc(v.q))).members;
          const word = v.level === "maintain" ? "read and index" : "read";
          fill(found, ms.length ? table(["Member", { actions: true }], ms.map((m) => [strong(m.email), button("plus", "Grant " + word, act(async () => {
            await api("PUT", `/api/libraries/${id}/grants/${m.id}`, { level: v.level }); toast("Access granted."); again();
          }), { small: true })])) : status("info", "No member found."));
        }, { inline: true, icon: "search", variant: "" }), found)];
  }

  if (tab === "manage") {
    body = [panel("Rename", form([{ name: "name", label: "Name", value: l.name, required: true, mono: true }], "Rename", async (v) => { await api("PATCH", "/api/libraries/" + id, v); toast("Library renamed."); again(); }, { inline: true, icon: "pencil", variant: "" })),
      panel("Visibility", p("This library is ", strong(l.visibility), ". Only an administrator can change that.")),
      panel("Delete", p("Deleting removes the library for everyone."), button("trash-2", "Delete library", sure("Delete library",
        p("Delete ", strong(l.name), " with all its ", strong(l.releases.length === 1 ? "1 release" : `${l.releases.length} releases`), ", notes and descriptions? ", consequence("danger", "This cannot be undone.")), "Delete library",
        async () => { await api("DELETE", "/api/libraries/" + id); location.hash = "#/libraries"; }, { icon: "trash-2" }), { variant: "danger" }))];
  }

  page({ title: l.name, crumbs: [["#/libraries", "Libraries"]],
    lead: [tag(LANG[l.language] || l.language), " ", tag(l.visibility), " Owner ", strong(l.owner.email), " · your access: ", accent(ACCESS[l.access] || l.access)] },
    jobLine, items.length > 1 ? tabs(items, tab, (t) => hrefWith("tab", t === "releases" ? null : t)) : null, body);
}
