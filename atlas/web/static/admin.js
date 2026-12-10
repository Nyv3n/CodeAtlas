/* Administration screens (docs/gui-spec.md). Administrators only; the API refuses everyone else. */
import { el, fill, icon, button, form, formDialog, table, tabs, emptyState, tag, badge, strong, mono, muted, p, help,
  consequence, sure, act, toast, panel, when, status, chip, link } from "./ui.js";
import { state, api, page, enc, hrefWith, pollJob } from "./core.js";

export async function adminMembers(q) {
  const [al, ms, libs] = await Promise.all([api("GET", "/api/admin/allowlist"), api("GET", "/api/admin/members"), api("GET", "/api/admin/libraries")]);
  const again = () => adminMembers(q);
  const items = [{ id: "allowlist", icon: "check", label: "Allow-list" }, { id: "members", icon: "users", label: "Members" }, { id: "libraries", icon: "library", label: "Libraries" }];
  const tab = items.some((t) => t.id === q.get("tab")) ? q.get("tab") : "allowlist";
  let body;
  if (tab === "allowlist") {
    body = [help("Only people with a listed, Google-verified email can sign in. ", strong("Removing an entry signs the person out and ends all their credentials at once.")),
      form([{ name: "email", label: "Email", type: "email", required: true }, { name: "note", label: "Note (optional)" }], "Allow", async (v) => { await api("POST", "/api/admin/allowlist", v); toast("Email allowed."); again(); },
        { inline: true, icon: "plus", variant: "" }),
      table(["Email", "Note", "Signed in", { actions: true }], al.allowlist.map((a) => [strong(a.email), a.note, a.signed_in ? badge("yes", "success") : badge("not yet", "neutral"),
        a.configured ? muted("set in the configuration") : button("ban", "Remove", sure("Remove from allow-list", p("Remove ", strong(a.email), "? ", consequence("danger", "They are signed out and their credentials end."), " Their libraries are kept."), "Remove",
          async () => { await api("DELETE", "/api/admin/allowlist?email=" + enc(a.email)); toast("Entry removed."); again(); }, { icon: "ban" }), { small: true, variant: "danger" })]))];
  }
  if (tab === "members") {
    body = table(["Email", "Name", "Role", "Last sign-in", { actions: true }], ms.members.map((m) => {
      const to = m.role === "admin" ? "member" : "admin";
      return [strong(m.email), m.name, m.role === "admin" ? badge("administrator", "accent") : tag("member"), when(m.last_login_at),
        [button("shield", m.role === "admin" ? "Make member" : "Make administrator", sure("Change role", p("Make ", strong(m.email), to === "admin" ? " an " : " a ", strong(to === "admin" ? "administrator" : "member"), "?"),
          "Change role", async () => { await api("PATCH", "/api/admin/members/" + m.id, { role: to }); toast("Role changed."); again(); }, { danger: false, icon: "shield" }), { small: true }),
        button("ban", "Remove", sure("Remove member", p("Remove ", strong(m.email), "? ", consequence("danger", "Sessions, credentials and working copies are deleted."), " Libraries and projects are kept."), "Remove member",
          async () => { await api("PATCH", "/api/admin/members/" + m.id, { status: "removed" }); toast("Member removed."); again(); }, { icon: "ban" }), { small: true, variant: "danger" })]];
    }));
  }
  if (tab === "libraries") {
    body = [help("Names and owners only: ", strong("an administrator does not see into private libraries"), "."),
      table(["Name", "Owner", "Visibility", { label: "Releases", num: true }, { actions: true }], libs.libraries.map((l) => {
        const toGlobal = l.visibility !== "global";
        return [el("strong", { class: "mono" }, l.name), [l.owner_email, l.owner_status === "removed" ? [" ", badge("removed", "warning")] : null], tag(l.visibility), l.releases,
          [button(toGlobal ? "users" : "lock", toGlobal ? "Make global" : "Make private", sure(toGlobal ? "Make library global" : "Make library private",
            toGlobal ? p("Make ", strong(l.name), " readable by ", strong("every member"), "?") : p("Make ", strong(l.name), " private? ", consequence("warning", "Only its owner and granted members keep access.")),
            toGlobal ? "Make global" : "Make private", async () => { await api("POST", `/api/admin/libraries/${l.id}/visibility`, { visibility: toGlobal ? "global" : "private" }); toast("Visibility changed."); again(); },
            { danger: !toGlobal, icon: toGlobal ? "users" : "lock" }), { small: true }),
          button("pencil", "Change owner", act(() => formDialog("Change owner", p("New owner of ", strong(l.name), "."),
            [{ name: "member", label: "Member", options: ms.members.map((m) => [String(m.id), m.email]) }], "Change owner",
            async (v) => { await api("POST", `/api/admin/libraries/${l.id}/owner`, { member: Number(v.member) }); toast("Owner changed."); again(); })), { small: true })]];
      }))];
  }
  page({ title: "Members", lead: "Who may sign in, who administers, and who owns what." }, tabs(items, tab, (t) => hrefWith("tab", t === "allowlist" ? null : t)), body);
}

export async function adminHosts() {
  const h = (await api("GET", "/api/admin/source-hosts")).source_hosts;
  page({ title: "Source hosts", lead: ["Git hosts the server may fetch repositories from. ", strong("Nothing else is ever contacted"), ", apart from Google for sign-in."] },
    form([{ name: "host", label: "Host", required: true, mono: true, placeholder: "github.com" }, { name: "platform", label: "Platform", options: [["github", "GitHub"], ["gitlab", "GitLab"], ["gitea", "Gitea / Forgejo"]] },
      { name: "internal", label: "On the internal network", options: [["", "no"], ["1", "yes"]], help: "Yes allows private addresses for this host only." }], "Permit host", async (v) => {
      await api("POST", "/api/admin/source-hosts", { host: v.host, platform: v.platform, internal: v.internal === "1" }); toast("Host permitted."); adminHosts();
    }, { inline: true, icon: "plus", variant: "" }),
    table(["Host", "Platform", "Internal network", { actions: true }], h.map((x) => [el("strong", { class: "mono" }, x.host), x.platform, x.internal ? badge("yes", "warning") : "no",
      button("ban", "Remove", sure("Remove source host", p("Remove ", el("strong", { class: "mono" }, x.host), "? ", consequence("warning", "Libraries linked to it can no longer be fetched.")), "Remove host",
        async () => { await api("DELETE", "/api/admin/source-hosts?host=" + enc(x.host)); toast("Host removed."); adminHosts(); }, { icon: "ban" }), { small: true, variant: "danger" })]),
    { empty: emptyState("No host is permitted yet, so no repository can be fetched.") }));
}

const OUTCOME = { ok: "success", denied: "warning", failed: "danger" };
export async function adminAudit(q) {
  const keys = ["action", "actor", "outcome"];
  const qs = keys.filter((k) => q.get(k)).map((k) => `${k}=${enc(q.get(k))}`).join("&");
  const ev = (await api("GET", "/api/admin/audit?limit=300" + (qs ? "&" + qs : ""))).events;
  const without = (k) => "#/admin/audit?" + keys.filter((x) => x !== k && q.get(x)).map((x) => `${x}=${enc(q.get(x))}`).join("&");
  const active = keys.filter((k) => q.get(k));
  const detail = (d) => (d && Object.keys(d).length ? Object.entries(d).map(([k, v]) => el("div", {}, muted(k + ": "), typeof v === "object" ? JSON.stringify(v) : String(v))) : null);
  page({ title: "Audit log", lead: ["Who did what, when, with what outcome. The newest ", strong("300"), " matching events."] },
    form([{ name: "action", label: "Action starts with", value: q.get("action") || "", mono: true }, { name: "actor", label: "Actor contains", value: q.get("actor") || "" },
      { name: "outcome", label: "Outcome", value: q.get("outcome") || "", options: [["", "any"], ["ok", "ok"], ["denied", "denied"], ["failed", "failed"]] }], "Filter", async (v) => {
      location.hash = "#/admin/audit?" + Object.entries(v).filter((x) => x[1]).map((x) => `${x[0]}=${enc(x[1])}`).join("&");
    }, { inline: true, icon: "list-filter", variant: "" }),
    active.length ? el("p", { class: "chips" }, active.map((k) => el("span", { class: "chip" }, el("span", {}, k + ": ", strong(q.get(k))), el("a", { href: without(k), class: "chip-x", "aria-label": `Remove filter ${k}`, title: `Remove filter ${k}` }, icon("x"))))) : null,
    table(["When", "Actor", "Action", "Target", "Outcome", "From", "Detail"], ev.map((e) => [when(e.ts), e.actor_label, mono(e.action), [e.target_type, " ", strong(String(e.target == null ? "" : e.target))],
      badge(e.outcome, OUTCOME[e.outcome] || "neutral"), mono(e.remote_addr || ""), el("div", { class: "detail" }, detail(e.detail))]),
    { empty: emptyState("No event matches these filters.") }));
}

export async function adminUsage() {
  const [u, ev] = await Promise.all([api("GET", "/api/admin/usage?days=7"), api("GET", "/api/admin/evals")]);
  const out = el("div", { class: "results" });
  const pr = state.projects.find((x) => String(x.id) === state.project);
  const flat = (o, pre) => Object.entries(o || {}).flatMap(([k, v]) => (v && typeof v === "object" && !Array.isArray(v) ? flat(v, pre + k + " / ") : [[pre + k, Array.isArray(v) ? JSON.stringify(v) : String(v)]]));
  page({ title: "Usage and evals", lead: ["The last ", strong(`${u.days} days`), ": ", Object.entries(u.totals).map((x, i) => [i ? ", " : "", strong(String(x[1])), " " + x[0].replace(/_/g, " ")]), ". Counts only, no queries or code of other members."] },
    panel("Per member", table(["Member", { label: "Requests", num: true }, { label: "Searches", num: true }, { label: "Nothing similar", num: true }, { label: "Errors", num: true }, { label: "Average ms", num: true }, "Last activity"],
      u.members.map((m) => [strong(m.email), m.requests, m.searches, m.nothing_similar, m.errors, m.avg_ms, when(m.last_at)]), { empty: emptyState("No requests in this period.") })),
    u.tools.length ? panel("Per tool and channel", table(["Tool", "Via", { label: "Requests", num: true }, { label: "Average ms", num: true }, { label: "Slowest ms", num: true }], u.tools.map((t) => [mono(t.tool), t.channel, t.requests, t.avg_ms, t.max_ms]))) : null,
    panel("Search quality checks", help("Fixed questions with known answers. A suite runs inside the project selected as the view, where the libraries it names must exist under those names. ",
      pr ? ["Selected: ", strong("Project " + pr.name), "."] : consequence("warning", "Select a project in the View selector first.")),
    table(["Suite", "Type", "Libraries", { label: "Questions", num: true }, { actions: true }], ev.suites.map((s) => [strong(s.title), tag(s.type), (s.libraries || []).map((l) => [el("span", { class: "tag mono" }, l), " "]), s.requests,
      button("refresh-cw", "Run", act(async () => {
        if (!state.project) throw new Error("Select a project in the View selector first.");
        fill(out, status("info", "Running ", strong(s.title), "…"));
        const r = await api("POST", "/api/admin/evals/run", { suite: s.id, project: Number(state.project) });
        fill(out, el("h3", {}, "Result: ", s.title, muted(` · ${r.seconds}s`)), table(["Metric", { label: "Value", num: true }], flat(r.metrics || r.summary, "").map(([k, v]) => [k, mono(v)]), { empty: emptyState("The run returned no metrics.") }));
      }), { small: true })]), { empty: emptyState("No eval suite is installed.") }), out));
}

export async function adminImport() {
  const jobLine = el("div", { class: "job-line" });
  page({ title: "Import and backup", lead: "Bring a proof-of-concept index in, and how backups are made." },
    panel("Import a proof-of-concept index", help("Upload the old ", mono("atlas.db"), ". Its libraries, releases, descriptions and notes are re-indexed here as ", strong("private libraries owned by you"), "."),
      form([{ name: "file", label: "atlas.db", type: "file", required: true }], "Import", async (v, f) => {
        const r = await api("POST", "/api/admin/import", f.querySelector("input[type=file]").files[0], true); await pollJob(r.job, jobLine);
      }, { icon: "upload", variant: "" }), jobLine),
    panel("Backup and restore", help("Run on the server, in the container. A backup contains everything, so there is no download through the browser."),
      el("pre", {}, "python -m atlas backup /data/backup-YYYY-MM-DD.db\npython -m atlas restore /data/backup-YYYY-MM-DD.db   (into an empty data directory)")));
}
