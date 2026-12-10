/* Indexing tokens, the two approval screens, My requests (docs/gui-spec.md). */
import { el, fill, icon, button, linkButton, form, formDialog, table, emptyState, badge, strong, mono, muted, p, help,
  consequence, sure, act, toast, when, status, secretBox, field } from "./ui.js";
import { state, api, page, enc, underHead } from "./core.js";

export async function tokens() {
  const [t, libs] = await Promise.all([api("GET", "/api/indexing-tokens"), api("GET", "/api/libraries")]);
  const mine = libs.libraries.filter((l) => l.can_maintain);
  let secret = null;
  const create = () => formDialog("New indexing token", help("A token never allows more than you may index yourself at the moment it is used."),
    [{ name: "label", label: "Label", help: "So you recognise it later." }, { name: "library", label: "For", options: [["", "all libraries I may index"]].concat(mine.map((l) => [String(l.id), l.name])) },
      { name: "days", label: "Valid for days", value: "30", help: "At most 90." }], "Create token",
    async (v) => { secret = (await api("POST", "/api/indexing-tokens", { label: v.label, library: v.library ? Number(v.library) : null, days: Number(v.days) || 30 })).secret; }, { icon: "plus" });
  const createBtn = (variant) => button("plus", "New token", act(async () => { if (await create()) { const s = secret; await tokens(); underHead(secretBox("New indexing token", s)); } }), { variant });
  page({ title: "Indexing tokens", action: createBtn("primary"),
    lead: ["For a script on your machine that sends code to the indexing interface. Set it as ", mono("CODEATLAS_INDEX_TOKEN"), " in your own shell; ", strong("never paste it into a conversation with an agent"), "."] },
  table(["Label", "Library", "Created", "Expires", "Last used", "State", { actions: true }], t.credentials.map((c) => [strong(c.label || "(no label)"), c.library || muted("all I may index"), when(c.created_at),
    when(c.expires_at), when(c.last_used_at) || "never", c.active ? badge("active", "success") : badge("ended", "neutral"),
    c.active ? button("ban", "Revoke", sure("Revoke token", p("Revoke ", strong(c.label || "this token"), "? ", consequence("danger", "Scripts using it stop working immediately.")), "Revoke",
      async () => { await api("DELETE", "/api/credentials/" + c.id); toast("Token revoked."); tokens(); }, { icon: "ban" }), { small: true, variant: "danger" }) : null]),
  { empty: emptyState("No indexing tokens yet.", createBtn()) }));
}

const decisionCard = (...kids) => el("div", { class: "decision" }, kids);

export async function device(q) {
  const title = "Approve a script";
  const code = (q.get("code") || "").toUpperCase();
  if (!code) return page({ title, narrow: true, lead: "A script on your machine printed a code. Enter it to continue." },
    form([{ name: "code", label: "Code shown by the script", required: true, mono: true, placeholder: "XXXX-XXXX" }], "Continue", async (v) => { location.hash = "#/device?code=" + enc(v.code); }));
  let d;
  try { d = await api("GET", "/api/device/" + enc(code)); } catch (e) {
    if (e.message === "signed out") throw e;
    return page({ title, narrow: true }, status("danger", "This code is unknown, already used or expired. Start again in the script."), p(linkButton("key-round", "Enter another code", "#/device")));
  }
  const decide = (decision) => act(async () => {
    await api("POST", "/api/device/" + enc(code), { decision });
    page({ title, narrow: true }, decision === "approve" ? status("success", strong("Approved. "), "The script continues on its own.") : status("info", strong("Refused. "), "The script got nothing."),
      p(linkButton("key-round", "Go to Indexing tokens", "#/tokens")));
  });
  page({ title, narrow: true }, decisionCard(
    p("A script asked to sign in as ", strong(state.me.email), " with the code ", el("strong", { class: "mono code-big" }, d.user_code), "."),
    p("If you approve, it may ", strong(d.grants), " for ", strong(`${d.lifetime_days} days`), "."),
    d.library_ok ? null : status("danger", "You have no library named ", strong(d.library), " that you may index into, so this cannot be approved."),
    p(consequence("warning", "Approve only if you started that script yourself just now.")),
    el("div", { class: "decision-actions" }, d.library_ok ? button("check", "Approve", decide("approve"), { variant: "primary" }) : null, button("x", "Refuse", decide("deny")))));
}

export async function consent(q) {
  const title = "Connect an agent";
  const txn = q.get("txn") || "";
  let c;
  try { c = await api("GET", "/api/consent?txn=" + enc(txn)); } catch (e) {
    if (e.message === "signed out") throw e;
    return page({ title, narrow: true }, status("danger", "This request is unknown, expired, or not for a project of yours. Start again in the client."), p(linkButton("boxes", "Go to Projects", "#/projects")));
  }
  const holder = el("div");
  if (!c.project && c.projects.length) fill(holder, field({ name: "project", label: "Project to connect", options: c.projects.map((x) => [String(x.id), x.name]) }));
  const decide = (decision) => act(async () => {
    const pick = holder.querySelector("select");
    const r = await api("POST", "/api/consent", { txn, decision, project: pick ? Number(pick.value) : undefined });
    location.href = r.redirect;
  });
  const can = c.project || c.projects.length;
  page({ title, narrow: true }, decisionCard(
    p("A client that calls itself ", strong(c.client_name), " wants to use CodeAtlas as ", strong(state.me.email), "."),
    help("The name is supplied by the client and is not verified. The address below is the part you can trust."),
    p(icon("external-link"), " After your decision you are sent back to ", el("strong", { class: "mono" }, c.redirect_host), "."),
    c.project ? p("It will be able to search the libraries of the project ", strong(c.project.name), " that you can read, and index code you write into your private working copy of that project.")
      : (c.projects.length ? holder : status("danger", "You have no project yet. ", linkButton("boxes", "Go to Projects", "#/projects", { small: true }))),
    p(consequence("warning", "Approve only if you started this connection yourself in that client.")),
    el("div", { class: "decision-actions" }, can ? button("check", "Approve", decide("approve"), { variant: "primary" }) : null, button("x", "Refuse", decide("deny")))));
}

export async function requests() {
  const PAGE = 200;
  const rows = [];
  const holder = el("div");
  const more = el("div", { class: "more-row" });
  const outcome = (x) => (x.error ? badge(x.error, "danger") : x.verdict ? badge(x.verdict, x.verdict === "weak" || x.verdict === "nothing_similar" ? "warning" : "neutral") : null);
  const draw = (last) => {
    fill(holder, table(["When", "Via", "Project", "Tool", "Query", "Outcome", { label: "Best", num: true }, { label: "ms", num: true }],
      rows.map((x) => [when(x.ts), x.channel, x.project || "", mono(x.tool), x.query || "", outcome(x), x.best_similarity == null ? "" : x.best_similarity, x.ms]),
      { empty: emptyState("No requests yet. They appear here once you or your agents search, check code or browse.", linkButton("search", "Go to Search", "#/search")) }));
    fill(more, last === PAGE ? button("chevron-down", "Load older requests", act(load)) : (rows.length ? muted("That is everything.") : null));
  };
  async function load() {
    const before = rows.length ? "&before=" + rows[rows.length - 1].id : "";
    const r = (await api("GET", `/api/requests?limit=${PAGE}${before}`)).requests;
    rows.push(...r);
    draw(r.length);
  }
  page({ title: "My requests", lead: ["What you and your agents asked, newest first. ", strong("Only you see this.")] }, holder, more);
  await load();
}
