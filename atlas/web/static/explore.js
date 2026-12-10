/* Browse, Entry, Search, Check code, Versions (docs/gui-spec.md). All of them look at the selected view (FR-038). */
import { el, fill, icon, button, linkButton, link, form, table, tabs, emptyState, tag, badge, strong, accent, mono, muted, p, help,
  consequence, sure, act, toast, panel, when, status, highlight, field, copyBlock } from "./ui.js";
import { state, api, page, enc, hrefWith, withProject, scopeChip } from "./core.js";

const entryHref = (fqn, lib) => "#/entry?fqn=" + enc(fqn) + (lib ? "&library=" + enc(lib) : "");
const libName = (lib) => String(lib || "").split("@")[0];
const scopeWords = () => (state.project ? "the selected project's libraries" : "every library you can read");

/* ---------------------------------------------------------------- package tree sidebar (Browse and Entry) */
const trees = new Map();
async function loadTree(lib) {
  const key = state.project + "|" + lib;
  if (!trees.has(key)) trees.set(key, await api("GET", withProject("/api/tree?library=" + enc(lib))));
  return trees.get(key);
}
function sidebar(sc, lib, t, current) {
  const pick = field({ name: "library", label: "Library", value: lib, on: { change: (ev) => { location.hash = "#/browse?library=" + enc(ev.target.value); } },
    options: sc.libraries.map((l) => [l.name, `${l.name} (${l.versions.map((v) => v.version).join(", ") || "nothing indexed"})`]) });
  const list = el("div", { class: "tree" });
  const draw = (needle) => {
    const n = needle.trim().toLowerCase();
    fill(list, t.packages.map((pk) => {
      const types = pk.types.filter((x) => !n || x.name.toLowerCase().includes(n) || (pk.package || "").toLowerCase().includes(n));
      if (!types.length) return null;
      const open = !!n || types.some((x) => x.fqn === current) || t.packages.length === 1;
      return el("details", { open }, el("summary", {}, icon("chevron-down"), el("span", { class: "mono" }, pk.package || "(default package)"), muted(" " + types.length)),
        el("ul", {}, types.map((x) => el("li", {}, el("a", { href: entryHref(x.fqn, lib), class: "mono", "aria-current": x.fqn === current ? "page" : null }, x.name)))));
    }));
    if (!list.firstChild) list.append(muted("No type matches."));
  };
  const filter = field({ name: "filter", label: "Filter types", on: { input: (ev) => draw(ev.target.value) } });
  draw("");
  const inner = el("div", { class: "side-inner", id: "side-inner" }, pick, t.packages.length ? [filter, list] : null);
  const toggle = button("folder-tree", "Packages", () => { const open = side.classList.toggle("open"); toggle.setAttribute("aria-expanded", String(open)); },
    { attrs: { class: "btn side-toggle", "aria-expanded": "false", "aria-controls": "side-inner" } });
  const side = el("aside", { class: "side", "aria-label": "Packages" }, toggle, inner);
  side.addEventListener("click", (ev) => { if (ev.target.closest("a")) { side.classList.remove("open"); toggle.setAttribute("aria-expanded", "false"); } });
  return side;
}
const withSide = (side, ...content) => el("div", { class: "explore" }, side, el("div", { class: "explore-main" }, content));

export async function browse(q) {
  const sc = await api("GET", withProject("/api/scope"));
  const lib = q.get("library") || (sc.libraries[0] && sc.libraries[0].name) || "";
  const head = { title: "Browse", chip: scopeChip(), lead: "Walk a library's packages and types." };
  if (!lib) return page(head, emptyState(state.project ? "This project has no libraries you can read." : "You can read no library yet.", linkButton("library", "Go to Libraries", "#/libraries")));
  const t = await loadTree(lib);
  const pkg = q.get("package");
  const one = pkg == null ? null : t.packages.find((x) => (x.package || "") === pkg);
  let content;
  if (!t.packages.length) content = emptyState(["Nothing is indexed in ", strong(lib), " yet."], linkButton("library", "Go to Libraries", "#/libraries"));
  else if (one) {
    content = [p(link("#/browse?library=" + enc(lib), "All packages"), " / ", el("strong", { class: "mono" }, one.package || "(default package)"), " · release ", mono(one.library)),
      table(["Type", "Kind", { label: "Visible members", num: true }, "Deprecated"], one.types.map((x) => [el("strong", {}, el("a", { href: entryHref(x.fqn, lib), class: "mono" }, x.name)), tag(x.kind), x.members,
        x.deprecated ? badge("deprecated", "warning") : null]))];
  } else {
    content = table(["Package", { label: "Types", num: true }, "Release"], t.packages.map((x) => [
      el("strong", {}, el("a", { href: "#/browse?library=" + enc(lib) + "&package=" + enc(x.package || ""), class: "mono" }, x.package || "(default package)")), x.types.length, mono(x.library)]));
  }
  page(head, withSide(sidebar(sc, lib, t, null), content));
}

/* ---------------------------------------------------------------- entry */
function overload(o) {
  return el("section", { class: "overload" }, el("h2", { class: "mono signature" }, o.signature),
    p(mono(o.library), o.location ? [" · ", mono(o.location)] : null),
    o.deprecated ? status("warning", strong("Deprecated: "), o.deprecated) : null,
    o.doc ? el("p", { class: "doc" }, o.doc) : null,
    o.summary ? status("info", strong("Hint, written by an agent: "), o.summary) : null,
    o.source ? el("pre", { class: "source" }, o.source) : null,
    (o.usage_examples || []).length ? [el("h3", {}, "Used like this"), el("ul", { class: "examples" }, o.usage_examples.map((u) => el("li", {}, el("pre", {}, u.snippet || JSON.stringify(u)), u.file ? muted(el("span", { class: "mono" }, `${u.file}:${u.line}`)) : null)))] : null);
}
const GROUPS = [["constructors", "Constructors"], ["static_methods", "Static methods"], ["instance_methods", "Instance methods"], ["fields", "Fields"], ["nested_types", "Nested types"], ["known_subtypes", "Known subtypes"]];
/** The member a signature line of a type belongs to, as an entry address; null when it cannot be told. */
function memberTarget(typeFqn, group, text) {
  if (group === "constructors") return null;
  const s = String(text).replace(/^\[DEPRECATED\]\s*/, "");
  let m;
  if (group === "fields") m = s.split("=")[0].trim().match(/([A-Za-z_$][\w$]*)\s*$/);
  else if (group === "nested_types" || group === "known_subtypes") return /^[\w$.]+$/.test(s) ? s : null;
  else m = s.match(/([A-Za-z_$][\w$]*)\s*\(/);
  return m ? typeFqn + "#" + m[1] : null;
}

export async function entry(q) {
  const fqn = q.get("fqn") || "", lib = q.get("library") || "";
  const again = () => entry(q);
  const e = await api("GET", withProject("/api/entry?fqn=" + enc(fqn) + (lib ? "&libraries=" + enc(lib) : "")));
  const name = e.fqn || fqn;
  let side = null;
  const treeLib = libName(lib || e.library);
  if (treeLib) {
    try { const [sc, t] = await Promise.all([api("GET", withProject("/api/scope")), loadTree(treeLib)]); if (sc.libraries.some((l) => l.name === treeLib)) side = sidebar(sc, treeLib, t, name.split("#")[0]); } catch (err) { side = null; }
  }
  const wrap = (...c) => (side ? withSide(side, c) : c);
  const crumbs = [["#/browse" + (treeLib ? "?library=" + enc(treeLib) : ""), "Browse"]];
  if (name.includes("#")) crumbs.push([entryHref(name.split("#")[0], lib), name.split("#")[0].split(".").pop()]);
  if (e.error) return page({ title: fqn || "Entry", mono: true, chip: scopeChip(), crumbs }, wrap(status("danger", e.error), p(linkButton("folder-tree", "Browse packages", "#/browse"))));

  const notes = await api("GET", withProject("/api/notes?fqn=" + enc(name) + (lib ? "&library=" + enc(libName(lib)) : "")));
  const body = [];
  if (e.overloads) body.push(e.overloads.map(overload));
  else {
    body.push(e.declaration ? el("p", { class: "mono signature" }, e.declaration) : null,
      p(tag(e.kind), " in ", mono(e.library || ""), e.language ? [" · ", e.language] : null, e.location ? [" · ", mono(e.location)] : null),
      e.deprecated ? status("warning", strong("Deprecated: "), e.deprecated) : null,
      e.import ? copyBlock(e.import) : null, e.doc ? el("p", { class: "doc" }, e.doc) : null);
    for (const [group, title] of GROUPS) {
      const items = e[group] || [];
      if (!items.length) continue;
      body.push(el("h2", {}, title, muted(" " + items.length)), el("ul", { class: "members" }, items.map((m) => {
        const text = typeof m === "string" ? m : (m.signature || m.fqn || JSON.stringify(m));
        const target = typeof m === "string" ? memberTarget(name, group, m) : m.fqn;
        return el("li", { class: "mono" }, target ? link(entryHref(target, lib), text) : text);
      })));
    }
  }
  body.push(el("section", { class: "notes" }, el("h2", {}, "Notes"), help("Notes are hints for people and agents, ", strong("not facts about the code"), "."),
    notes.error ? status("info", notes.error) : table(["Note", "By", "Applies to", "When", { actions: true }], notes.notes.map((n) => [n.text, n.author, mono(n.versions), when(n.created_at),
      n.mine ? button("trash-2", "Delete", sure("Delete note", p("Delete your note on ", el("strong", { class: "mono" }, name), "?"), "Delete note",
        async () => { await api("DELETE", "/api/notes/" + n.id); toast("Note deleted."); again(); }, { icon: "trash-2" }), { small: true, variant: "danger" }) : null]), { empty: emptyState("No notes yet.") }),
    form([{ name: "text", label: "Add a note", type: "textarea", rows: 3, mono: false, required: true }, { name: "versions", label: "Applies to versions", value: "*", mono: true, help: "* means all versions." }], "Add note", async (v) => {
      const r = await api("POST", "/api/notes", { fqn: name, text: v.text, versions: v.versions, library: libName(lib), project: state.project || undefined });
      if (r.error) throw new Error(r.error);
      toast("Note added."); again();
    }, { icon: "plus", variant: "" })));
  page({ title: name, mono: true, chip: scopeChip(), crumbs, action: linkButton("history", "History across releases", "#/versions?tab=history&fqn=" + enc(name)) }, wrap(el("div", { class: "reading" }, body)));
}

/* ---------------------------------------------------------------- search */
const explainLine = (x) => {
  if (!x) return null;
  const ranks = Object.entries(x.ranks || {}).map(([k, v]) => `${k} #${v}`);
  const factors = Object.entries(x.factors || {}).filter(([, v]) => v !== 1).map(([k, v]) => `${k} ×${v}`);
  return el("div", { class: "explain" }, ranks.length ? el("div", {}, muted("Ranked: "), ranks.join(" · ")) : null, factors.length ? el("div", {}, muted("Adjusted: "), factors.join(" · ")) : null);
};
const MATCH = { strong: "success", good: "success", exact: "success", weak: "warning" };
export async function search() {
  const out = el("div", { class: "results" });
  const run = async (v) => {
    const r = await api("POST", "/api/search", Object.assign({}, v, { project: state.project || undefined, limit: 20 }));
    if (r.error) return fill(out, status("danger", r.error));
    const words = (v.query || "").split(/\s+/);
    fill(out, r.nothing_similar ? status("warning", strong("Nothing similar: "), "even the best result is only a weak match.") : null,
      table([{ label: "#", num: true }, "Entry", "Match", { label: "Similarity", num: true }, "Library", "Why it ranks here"], r.results.map((x, i) => [i + 1,
        [el("strong", {}, el("a", { href: entryHref(x.fqn, x.library), class: "mono" }, highlight(x.signature, words))),
          el("div", { class: "result-sub" }, el("span", { class: "mono" }, x.fqn), (x.summary || x.doc) ? [": ", highlight(x.summary || x.doc, words)] : null)],
        x.match ? badge(x.match, MATCH[x.match] || "neutral") : null, x.similarity == null ? "" : x.similarity,
        [el("span", { class: "mono nowrap" }, x.library), x.requires_newer_language ? [" ", badge("needs a newer language", "warning")] : null], explainLine(r.explain[i])]),
      { empty: emptyState("No results. Try other words, or describe what the method should do.") }));
  };
  page({ title: "Search", chip: scopeChip(), lead: ["The same search an agent uses, in ", strong(scopeWords()), "."] },
    form([{ name: "query", label: "What it should do", wide: true, placeholder: "for example: translate colour codes in a string" },
      el("details", { class: "more wide" }, el("summary", {}, icon("chevron-down"), el("span", {}, "More options")), el("div", { class: "more-body" },
        field({ name: "code", label: "Sketch of the method you expect (optional)", type: "textarea", rows: 3 }),
        field({ name: "signature", label: "Signature shape (optional)", mono: true, placeholder: "(String, int) -> boolean" }),
        field({ name: "kind", label: "Kind", options: [["", "any"], ["method", "method"], ["type", "type"], ["field", "field"], ["constructor", "constructor"]] }),
        field({ name: "libraries", label: "Only these libraries (optional)", help: "Names as shown in the view, separated by commas." }),
        field({ name: "language", label: "Language (optional)", options: [["", "the view's"], ["java", "Java"], ["csharp", "C#"]] }),
        field({ name: "language_version", label: "Language version (optional)" })))],
    "Search", run, { icon: "search" }), out);
}

/* ---------------------------------------------------------------- check code */
const VERDICT = { ok: "success", clean: "success", verified: "success", problems: "danger", failed: "danger", warnings: "warning" };
export async function check() {
  const out = el("div", { class: "results" });
  const list = (items, kind) => el("ul", { class: "findings" }, items.map((x) => el("li", {}, icon(kind === "danger" ? "circle-alert" : "triangle-alert"), el("div", {},
    el("strong", {}, "Line " + x.line + ": "), x.problem, x.did_you_mean ? [" ", muted("Did you mean "), mono([].concat(x.did_you_mean).join(", ")), "?"] : null))));
  page({ title: "Check code", chip: scopeChip(), lead: ["Checks code against ", strong(scopeWords()), ", as agents do before finishing."] },
    form([{ name: "code", label: "Code", type: "textarea", rows: 12, wide: true, help: "One file. Paste the whole file including its imports." }], "Check code", async (v) => {
      const r = await api("POST", "/api/check", { code: v.code, project: state.project || undefined });
      if (r.error) return fill(out, status("danger", r.error));
      const unchecked = r.checked === false;
      fill(out, unchecked ? status("warning", strong("Not checked: "), r.note || "language not supported", ". Nothing is claimed as verified.")
        : p("Verdict: ", badge(r.verdict || "unknown", VERDICT[r.verdict] || ((r.problems || []).length ? "danger" : "success")), (r.scope || []).length ? [" · checked against ", (r.scope || []).map((s) => [mono(s), " "])] : null),
      (r.problems || []).length ? [el("h2", {}, "Problems", muted(" " + r.problems.length)), list(r.problems, "danger")] : null,
      (r.warnings || []).length ? [el("h2", {}, "Warnings", muted(" " + r.warnings.length)), list(r.warnings, "warning")] : null);
    }, { icon: "scan-search" }), out);
}

/* ---------------------------------------------------------------- versions */
export async function versions(q) {
  const tab = q.get("tab") === "history" || (q.get("fqn") && !q.get("tab")) ? "history" : "compare";
  const out = el("div", { class: "results" });
  const items = [{ id: "compare", icon: "git-compare", label: "Compare two releases" }, { id: "history", icon: "history", label: "History of one name" }];
  const head = { title: "Versions", chip: scopeChip(), lead: "What changed between two releases, and where one name exists." };
  const nav = tabs(items, tab, (t) => "#/versions" + (t === "history" ? "?tab=history" : ""));
  if (tab === "history") {
    const show = async (fqn) => {
      const r = await api("GET", withProject("/api/history?fqn=" + enc(fqn)));
      fill(out, r.error ? status("danger", r.error) : table(["Library", "Signature", "In versions", "Deprecated"], r.history.map((h) => [strong(h.library), mono(h.signature),
        [].concat(h.versions || h.in_versions || []).map((v) => [el("span", { class: "tag mono" }, v), " "]), h.deprecated ? badge("deprecated", "warning") : null]),
      { empty: emptyState("Not found in any release you can read.") }));
    };
    page(head, nav, form([{ name: "fqn", label: "Full name", value: q.get("fqn") || "", required: true, mono: true, wide: true, placeholder: "com.pkg.Type#method" }], "Show history",
      async (v) => { history.replaceState(null, "", "#/versions?tab=history&fqn=" + enc(v.fqn)); await show(v.fqn); }, { icon: "history", inline: true }), out);
    if (q.get("fqn")) act(() => show(q.get("fqn")))();
    return;
  }
  const sc = await api("GET", withProject("/api/scope"));
  const libs = sc.libraries.filter((l) => l.versions.length);
  if (!libs.length) return page(head, nav, emptyState("No library with an indexed release in this view.", linkButton("library", "Go to Libraries", "#/libraries")));
  const fromHolder = el("div"), toHolder = el("div");
  const drawVersions = (name) => {
    const vs = (libs.find((l) => l.name === name) || libs[0]).versions.map((v) => [v.version, v.version]);
    fill(fromHolder, field({ name: "from", label: "From version", options: vs, value: vs.length > 1 ? vs[1][0] : vs[0][0] }));
    fill(toHolder, field({ name: "to", label: "To version", options: vs, value: vs[0][0] }));
  };
  const sec = (title, list, f) => (list && list.length ? [el("h2", {}, title, muted(" " + list.length)), el("ul", { class: "members" }, list.map((x) => el("li", { class: "mono" }, f ? f(x) : x)))] : null);
  page(head, nav, form([{ name: "library", label: "Library", options: libs.map((l) => [l.name, l.name]), on: { change: (ev) => drawVersions(ev.target.value) } }, fromHolder, toHolder], "Compare", async (v) => {
    const r = await api("GET", withProject(`/api/diff?library=${enc(v.library)}&from=${enc(v.from)}&to=${enc(v.to)}`));
    if (r.error) return fill(out, status("danger", r.error));
    const sum = Object.entries(r.summary || {});
    fill(out, sum.length ? p(sum.map(([k, n], i) => [i ? " · " : "", strong(String(n)), " " + k.replace(/_/g, " ")])) : null,
      sec("Removed", r.removed), sec("Added", r.added), sec("Newly deprecated", r.newly_deprecated, (x) => [x.fqn, muted(": " + x.reason)]),
      sec("Changed", r.changed, (x) => [x.fqn, muted(": " + x.changed.join(", ") + (x.from ? ` (${x.from} -> ${x.to})` : ""))]),
      !(r.removed || []).length && !(r.added || []).length && !(r.newly_deprecated || []).length && !(r.changed || []).length ? status("success", "No differences between these releases.") : null);
  }, { icon: "git-compare", inline: true }), out);
  drawVersions(libs[0].name);
}
