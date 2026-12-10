/* State, the JSON API and the page frame shared by every screen. */
import { el, fill, icon, link, status, badge, chip } from "./ui.js";

export const state = { me: null, csrf: "", project: sessionStorage.getItem("project") || "", projects: [] };
export const hooks = { signedOut: () => {}, rerender: () => {}, projectsChanged: () => {} };
export const main = () => document.getElementById("main");
export const enc = encodeURIComponent;

export async function api(method, path, body, raw) {
  const opt = { method, headers: {}, credentials: "same-origin" };
  if (method !== "GET") opt.headers["X-CSRF-Token"] = state.csrf;
  if (raw) opt.body = body;
  else if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
  const r = await fetch(path, opt);
  let data = null;
  try { data = await r.json(); } catch (e) { data = null; }
  if (r.status === 401) { state.me = null; hooks.signedOut(); throw new Error("signed out"); }
  if (!r.ok) throw new Error((data && data.message) || `request failed (${r.status})`);
  return data;
}
export const withProject = (path) => (state.project ? path + (path.includes("?") ? "&" : "?") + "project=" + state.project : path);
export async function loadProjects() { state.projects = (await api("GET", "/api/projects")).projects; hooks.projectsChanged(); }
export const activeProject = () => state.projects.find((x) => String(x.id) === state.project) || null;

/** The view the explore screens look at, shown on each of them (FR-038). */
export function scopeChip() {
  const pr = activeProject();
  return chip("list-filter", "View: ", el("strong", {}, pr ? "Project " + pr.name : "Everything I can read"));
}

/** head: {title, lead, action, crumbs: [[href, text]], chip, mono (title is a code name), narrow} */
export function page(head, ...kids) {
  const h = typeof head === "string" ? { title: head } : head;
  document.title = h.title + " · CodeAtlas";
  const name = document.getElementById("pagename");
  if (name) name.textContent = h.title;
  fill(main(),
    h.crumbs ? el("nav", { class: "crumbs", "aria-label": "Breadcrumb" }, h.crumbs.map((c) => [link(c[0], c[1]), el("span", { class: "sep", "aria-hidden": "true" }, "/")]), el("span", { "aria-current": "page" }, h.title)) : null,
    el("header", { class: "page-head" + (h.narrow ? " narrow" : "") },
      el("div", { class: "page-title" }, h.chip || null, el("h1", { class: h.mono ? "mono" : "", tabindex: "-1" }, h.title), h.lead ? el("p", { class: "lead" }, h.lead) : null),
      h.action ? el("div", { class: "page-action" }, h.action) : null),
    el("div", { class: "page-body" + (h.narrow ? " narrow" : "") }, kids));
}
/** Put a notice (for example a one-time secret) directly under the page head. */
export function underHead(node) {
  const h = main().querySelector(".page-head");
  if (!h) return;
  h.after(node);
  node.scrollIntoView({ block: "center" });
  const b = node.querySelector("button"); if (b) b.focus({ preventScroll: true });
}

const JOB_KIND = { queued: "neutral", running: "accent", done: "success", failed: "danger" };
/** Follow an indexing job in `out` until it ends; returns the job. */
export async function pollJob(id, out) {
  for (;;) {
    const j = await api("GET", "/api/jobs/" + id);
    const counts = j.status === "done" && j.counts ? Object.entries(j.counts).map((x) => `${x[1]} ${x[0]}`).join(", ") : "";
    fill(out, el("div", { class: "status " + (j.status === "failed" ? "danger" : j.status === "done" ? "success" : "info"), role: "status" },
      icon(j.status === "failed" ? "circle-alert" : j.status === "done" ? "circle-check" : "refresh-cw", 18),
      el("div", {}, "Indexing job ", el("span", { class: "mono" }, String(id)), " ", badge(j.status, JOB_KIND[j.status]), " ", j.progress || "", j.error ? el("strong", {}, " " + j.error) : null, counts ? " " + counts : "")));
    if (j.status === "done" || j.status === "failed") return j;
    await new Promise((r) => setTimeout(r, 1500));
  }
}
export function notAvailable(message) {
  page({ title: "Not available" }, status("danger", message), el("p", {}, el("a", { class: "btn", href: "#/libraries" }, icon("library"), el("span", {}, "Go to Libraries"))));
}
/** Address of the current screen with one query value changed (tabs live in the URL). */
export function hrefWith(key, value) {
  const [path, query] = (location.hash || "#/libraries").split("?");
  const q = new URLSearchParams(query || "");
  if (value == null || value === "") q.delete(key); else q.set(key, value);
  const s = q.toString();
  return path + (s ? "?" + s : "");
}
