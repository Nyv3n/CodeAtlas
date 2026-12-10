/* CodeAtlas web interface: shell, navigation and router. Behaviour: docs/gui-spec.md. Look: docs/design-guide.md.
   Plain DOM modules, no framework, no build step; every value from the server is set as text. */
import { el, fill, icon, button, act, menuButton, skeleton, emptyState, linkButton, initials, tabs } from "./ui.js";
import { state, hooks, api, main, enc, page, loadProjects, notAvailable } from "./core.js";
import { libraries, library } from "./libraries.js";
import { projects, project } from "./projects.js";
import { browse, entry, search, check, versions } from "./explore.js";
import { tokens, device, consent, requests } from "./account.js";
import { adminMembers, adminHosts, adminAudit, adminUsage, adminImport } from "./admin.js";

const NAV = [["#/libraries", "library", "Libraries", /^#\/librar/], ["#/projects", "boxes", "Projects", /^#\/project/],
  ["#/browse", "folder-tree", "Browse", /^#\/(browse|entry)/], ["#/search", "search", "Search", /^#\/search/],
  ["#/check", "scan-search", "Check code", /^#\/check/], ["#/versions", "git-compare", "Versions", /^#\/versions/]];
const PERSONAL = [["#/tokens", "key-round", "Indexing tokens", /^#\/tokens/], ["#/requests", "inbox", "My requests", /^#\/requests/]];
const ADMIN = [["#/admin/members", "users", "Members"], ["#/admin/hosts", "server", "Source hosts"], ["#/admin/audit", "history", "Audit log"],
  ["#/admin/usage", "chart-column", "Usage and evals"], ["#/admin/import", "upload", "Import and backup"]];
const path = () => (location.hash || "#/libraries").split("?")[0];
const isAdmin = () => state.me && state.me.role === "admin";

/* ---------------------------------------------------------------- theme (follows the system unless chosen) */
function setTheme(choice) {
  if (choice === "light" || choice === "dark") { document.documentElement.dataset.theme = choice; localStorage.setItem("theme", choice); }
  else { delete document.documentElement.dataset.theme; localStorage.removeItem("theme"); }
}
function themeChoice() {
  const now = localStorage.getItem("theme") || "system";
  return el("fieldset", { class: "theme" }, el("legend", {}, "Theme"), [["system", "System"], ["light", "Light"], ["dark", "Dark"]].map(([v, t]) =>
    el("label", {}, el("input", { type: "radio", name: "theme", value: v, checked: v === now, on: { change: () => setTheme(v) } }), " " + t)));
}

/* ---------------------------------------------------------------- sign-in */
function renderSignIn() {
  document.body.classList.add("signed-out");
  document.getElementById("top").replaceChildren();
  document.title = "Sign in · CodeAtlas";
  const next = "/" + (location.hash || "");
  fill(main(), el("div", { class: "signin" }, el("div", { class: "signin-card" },
    el("div", { class: "brand" }, icon("logo", 24), el("span", {}, "CodeAtlas")),
    el("h1", {}, "Sign in"), el("p", {}, "Sign in to continue."),
    linkButton("circle-user", "Sign in with Google", "/auth/login?next=" + enc(next), { variant: "primary" }))));
}

/* ---------------------------------------------------------------- header and navigation */
function viewSelect(id) {
  const sel = el("select", { id, on: { change: () => { state.project = sel.value; sessionStorage.setItem("project", sel.value); renderShell(); route(); } } },
    el("option", { value: "" }, "Everything I can read"),
    state.projects.map((x) => el("option", { value: x.id, selected: String(x.id) === state.project }, "Project: " + x.name)));
  return el("div", { class: "view-select" }, el("label", { for: id }, icon("list-filter"), el("span", {}, "View")), sel);
}
const navLink = (i, cur) => el("a", { href: i[0], "aria-current": cur ? "page" : null }, icon(i[1], 18), el("span", {}, i[2]));
const isCurrent = (i) => (i[3] ? i[3].test(path()) : path() === i[0]);

function renderShell() {
  document.body.classList.remove("signed-out");
  const onAdmin = path().startsWith("#/admin/");
  const adminMenu = isAdmin() ? menuButton(
    el("button", { type: "button", class: "nav-btn" + (onAdmin ? " current" : "") }, icon("shield", 18), el("span", {}, "Admin"), icon("chevron-down")),
    () => el("nav", { class: "menu-list", "aria-label": "Administration" }, ADMIN.map((i) => navLink(i, isCurrent(i))))) : null;
  const who = state.me.name || state.me.email;
  const account = menuButton(
    el("button", { type: "button", class: "account-btn", "aria-label": "Account: " + who }, el("span", { class: "avatar", "aria-hidden": "true" }, initials(who)), el("span", { class: "account-name" }, who)),
    () => [el("p", { class: "menu-head" }, icon("circle-user"), el("span", {}, state.me.email)),
      el("nav", { class: "menu-list", "aria-label": "Account" }, PERSONAL.map((i) => navLink(i, isCurrent(i)))), themeChoice(),
      button("log-out", "Sign out", act(async () => { await api("POST", "/auth/logout", {}); state.me = null; renderSignIn(); }))], "right");

  const panel = el("div", { class: "nav-panel", id: "nav-panel", hidden: true });
  const menuBtn = button("menu", "Menu", () => togglePanel(), { attrs: { class: "btn menu-btn", "aria-expanded": "false", "aria-controls": "nav-panel" } });
  const onKey = (ev) => { if (ev.key === "Escape") { togglePanel(false); menuBtn.focus(); } };
  function togglePanel(open) {
    const show = open === undefined ? panel.hidden : open;
    if (show) fill(panel, viewSelect("view-panel"), el("nav", { "aria-label": "All pages" }, NAV.concat(PERSONAL).map((i) => navLink(i, isCurrent(i))),
      isAdmin() ? [el("p", { class: "eyebrow" }, "Admin"), ADMIN.map((i) => navLink(i, isCurrent(i)))] : null));
    panel.hidden = !show; menuBtn.setAttribute("aria-expanded", String(show));
    document[show ? "addEventListener" : "removeEventListener"]("keydown", onKey);
  }
  panel.addEventListener("click", (ev) => { if (ev.target.closest("a")) togglePanel(false); });

  fill(document.getElementById("top"),
    el("a", { class: "skip", href: "#main" , on: { click: (ev) => { ev.preventDefault(); main().focus(); } } }, "Skip to content"),
    el("div", { class: "header-bar" },
      el("a", { class: "brand", href: "#/libraries", "aria-label": "CodeAtlas, home" }, icon("logo", 24), el("span", {}, "CodeAtlas")),
      el("span", { id: "pagename", class: "pagename" }),
      el("nav", { class: "main-nav", "aria-label": "Main" }, NAV.map((i) => navLink(i, isCurrent(i))), adminMenu),
      el("div", { class: "header-right" }, viewSelect("view-header"), menuBtn, account)),
    el("div", { class: "band" }), panel,
    onAdmin ? el("div", { class: "subnav" }, tabs(ADMIN.map((i) => ({ id: i[0], icon: i[1], label: i[2] })), path(), (id) => id, "Administration")) : null);
}

/* ---------------------------------------------------------------- router */
const routes = [[/^#\/libraries$/, libraries], [/^#\/library\/(\d+)$/, library], [/^#\/projects$/, projects], [/^#\/project\/(\d+)$/, project],
  [/^#\/tokens$/, tokens], [/^#\/device$/, device], [/^#\/consent$/, consent], [/^#\/browse$/, browse], [/^#\/entry$/, entry], [/^#\/search$/, search],
  [/^#\/check$/, check], [/^#\/versions$/, versions], [/^#\/requests$/, requests], [/^#\/admin\/members$/, adminMembers], [/^#\/admin\/hosts$/, adminHosts],
  [/^#\/admin\/audit$/, adminAudit], [/^#\/admin\/usage$/, adminUsage], [/^#\/admin\/import$/, adminImport]];
let lastPath = null;
async function route() {
  if (!state.me) return;
  if (!location.hash) { history.replaceState(null, "", "#/libraries"); }
  const [pth, query] = location.hash.split("?");
  const q = new URLSearchParams(query || "");
  const moved = pth !== lastPath;
  lastPath = pth;
  renderShell();
  for (const [re, fn] of routes) {
    const m = pth.match(re);
    if (!m) continue;
    if (moved) { fill(main(), skeleton(6)); window.scrollTo(0, 0); }
    if (pth.startsWith("#/admin/") && !isAdmin()) {
      return page({ title: "Admins only" }, emptyState("This page is for administrators.", linkButton("library", "Go to Libraries", "#/libraries")));
    }
    try { await (m[1] ? fn(m[1], q) : fn(q)); } catch (e) { if (e.message !== "signed out") notAvailable(e.message); }
    if (moved) { const h = main().querySelector("h1"); if (h) h.focus({ preventScroll: true }); }
    return;
  }
  page({ title: "Page not found" }, emptyState("There is no page at this address.", linkButton("library", "Go to Libraries", "#/libraries")));
}

async function start() {
  hooks.signedOut = renderSignIn;
  hooks.rerender = route;
  hooks.projectsChanged = () => { if (state.me) renderShell(); };
  try {
    const me = await api("GET", "/api/me");
    state.me = Object.assign({}, me.member, { public_url: me.public_url });
    state.csrf = me.csrf;
  } catch (e) { if (e.message !== "signed out") fill(main(), el("p", {}, "The service cannot be reached. Reload to try again.")); return; }
  await loadProjects();
  if (state.project && !state.projects.some((x) => String(x.id) === state.project)) { state.project = ""; sessionStorage.removeItem("project"); }
  window.addEventListener("hashchange", route);
  route();
}
start();
