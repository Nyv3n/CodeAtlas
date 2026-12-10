/* Shared components (docs/design-guide.md section 8). Every screen builds from these; none defines its own
   buttons, tables, forms or colours. Plain DOM: every value from the server is set as text, never as HTML. */
import { ICONS } from "./icons.js";

const SVG = "http://www.w3.org/2000/svg";
let uid = 0;
export const nextId = (p) => `${p}-${++uid}`;

export function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "on") for (const [ev, fn] of Object.entries(v)) e.addEventListener(ev, fn);
    else if (k === "class") { if (v) e.className = v; }
    else if (v === true) e.setAttribute(k, "");
    else if (v !== false && v != null) e.setAttribute(k, v);
  }
  add(e, kids);
  return e;
}
function add(node, kids) {
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false && kid !== "") node.append(kid.nodeType ? kid : String(kid));
}
export function fill(node, ...kids) { node.replaceChildren(); add(node, kids); return node; }

/* ---------------------------------------------------------------- icons */
export function icon(name, size) {
  const shapes = ICONS[name];
  if (!shapes) throw new Error("unknown icon " + name);
  const svg = document.createElementNS(SVG, "svg");
  const px = String(size || 16);
  for (const [k, v] of Object.entries({ viewBox: "0 0 24 24", width: px, height: px, fill: "none", stroke: "currentColor",
    "stroke-width": "1.75", "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true", focusable: "false", class: "icon" })) svg.setAttribute(k, v);
  for (const [tag, attrs] of shapes) {
    const s = document.createElementNS(SVG, tag);
    for (const [k, v] of Object.entries(attrs)) s.setAttribute(k, v);
    svg.append(s);
  }
  return svg;
}

/* ---------------------------------------------------------------- text and emphasis (section 6.1) */
export const strong = (...t) => el("strong", {}, t);
export const accent = (...t) => el("strong", { class: "em-accent" }, t);
export const mono = (...t) => el("span", { class: "mono" }, t);
export const code = (...t) => el("code", {}, t);
export const muted = (...t) => el("span", { class: "muted" }, t);
export const p = (...t) => el("p", {}, t);
export const help = (...t) => el("p", { class: "help" }, t);
export const tag = (text) => el("span", { class: "tag" }, text);
const STATUS_ICON = { success: "circle-check", warning: "triangle-alert", danger: "circle-alert", info: "info" };
/** A consequence or outcome inside a sentence: bold, coloured, with its icon. */
export const consequence = (kind, ...t) => el("strong", { class: "em-status " + kind }, icon(STATUS_ICON[kind]), " ", t);
/** Pill badge for a status. kind: success | warning | danger | accent | neutral. */
export const badge = (text, kind) => el("span", { class: "badge " + (kind || "neutral") }, text);
/** Block message with icon; errors are announced. */
export function status(kind, ...t) {
  return el("div", { class: "status " + kind, role: kind === "danger" ? "alert" : "status" }, icon(STATUS_ICON[kind], 18), el("div", {}, t));
}
/** Text with the given words wrapped in <mark> (search matches). */
export function highlight(text, words) {
  const ws = (words || []).map((w) => w.toLowerCase()).filter((w) => w.length > 1);
  const s = String(text == null ? "" : text);
  if (!ws.length) return [s];
  const out = [], low = s.toLowerCase();
  let i = 0;
  while (i < s.length) {
    let at = -1, len = 0;
    for (const w of ws) { const j = low.indexOf(w, i); if (j >= 0 && (at < 0 || j < at || (j === at && w.length > len))) { at = j; len = w.length; } }
    if (at < 0) break;
    if (at > i) out.push(s.slice(i, at));
    out.push(el("mark", {}, s.slice(at, at + len)));
    i = at + len;
  }
  if (i < s.length) out.push(s.slice(i));
  return out;
}
export const when = (ts) => (ts ? new Date(ts * 1000).toLocaleString() : "");

/* ---------------------------------------------------------------- buttons and links */
/** opts: variant (default | primary | danger | link), type, small, bare (icon only; needs label for aria), title, attrs */
export function button(iconName, label, onClick, opts) {
  const o = opts || {};
  const cls = ["btn", o.variant || "", o.small ? "small" : "", o.bare ? "bare" : ""].filter(Boolean).join(" ");
  const attrs = Object.assign({ type: o.type || "button", class: cls }, o.attrs || {});
  if (o.bare) { attrs["aria-label"] = label; attrs.title = label; }
  if (onClick) attrs.on = { click: onClick };
  return el("button", attrs, icon(iconName), o.bare ? null : el("span", {}, label));
}
export function linkButton(iconName, label, href, opts) {
  const o = opts || {};
  return el("a", Object.assign({ href, class: ["btn", o.variant || "", o.small ? "small" : ""].filter(Boolean).join(" ") }, o.attrs || {}), icon(iconName), el("span", {}, label));
}
export const link = (href, ...text) => el("a", { href }, text);
export function copyButton(text, label, opts) {
  const o = opts || {};
  const word = label || "Copy";
  const b = button("copy", word, async () => {
    let ok = true;
    try { await navigator.clipboard.writeText(text); } catch (e) { ok = false; }
    if (!o.bare) b.lastChild.textContent = ok ? "Copied" : "Copy failed";
    b.classList.add(ok ? "ok" : "bad");
    b.setAttribute("aria-label", ok ? "Copied" : "Copy failed");
    setTimeout(() => { if (!o.bare) b.lastChild.textContent = word; b.classList.remove("ok", "bad"); b.setAttribute("aria-label", word); }, 2000);
  }, { small: true, bare: o.bare });
  b.setAttribute("aria-live", "polite");
  return b;
}
/** A value to copy: monospace block with its Copy button. */
export function copyBlock(text) { return el("div", { class: "copy-block" }, el("pre", {}, text), copyButton(text)); }

/* ---------------------------------------------------------------- toasts and errors */
function toastHost() {
  let h = document.getElementById("toasts");
  if (!h) { h = el("div", { id: "toasts", class: "toasts" }); document.body.append(h); }
  return h;
}
export function toast(text, kind) {
  const k = kind || "success";
  const t = el("div", { class: "toast status " + k, role: k === "danger" ? "alert" : "status" }, icon(STATUS_ICON[k], 18), el("div", {}, text));
  const close = () => t.remove();
  if (k === "danger") t.append(button("x", "Dismiss", close, { bare: true, small: true }));
  else setTimeout(close, 4000);
  toastHost().append(t);
}
export function fail(e) { if (e && e.message !== "signed out") toast(e.message || String(e), "danger"); }
/** Wrap an event handler: errors become an error toast. */
export function act(fn) { return async (ev) => { if (ev && ev.preventDefault) ev.preventDefault(); try { await fn(ev); } catch (e) { fail(e); } }; }

/* ---------------------------------------------------------------- forms */
/** field: {name, label, type, value, placeholder, required, options:[[value,text]], rows, help, mono, on} */
export function field(x) {
  const id = nextId("f");
  const helpId = x.help ? id + "-h" : null;
  const common = { id, name: x.name, "aria-describedby": helpId, required: !!x.required };
  let input;
  if (x.options) input = el("select", common, x.options.map((o) => el("option", { value: o[0], selected: String(o[0]) === String(x.value == null ? "" : x.value) }, o[1])));
  else if (x.type === "textarea") input = el("textarea", Object.assign(common, { rows: x.rows || 8, placeholder: x.placeholder, class: x.mono === false ? "" : "mono", spellcheck: "false" }), x.value || "");
  else input = el("input", Object.assign(common, { type: x.type || "text", value: x.value, placeholder: x.placeholder, autocomplete: x.type === "password" ? "off" : null, class: x.mono ? "mono" : "" }));
  if (x.on) for (const [ev, fn] of Object.entries(x.on)) input.addEventListener(ev, fn);
  return el("div", { class: "field" + (x.wide ? " wide" : "") }, el("label", { for: id }, x.label),
    input, x.help ? el("p", { class: "help", id: helpId }, x.help) : null);
}
/** opts: icon, inline (fields in a row), variant, extra (nodes after the button). onSubmit(values, formElement). Errors show in the form. */
export function form(fields, submitLabel, onSubmit, opts) {
  const o = opts || {};
  const err = el("div", { class: "form-error" });
  const submit = button(o.icon || "check", submitLabel, null, { type: "submit", variant: o.variant === undefined ? "primary" : o.variant });
  const f = el("form", { class: "form" + (o.inline ? " inline" : ""), novalidate: false, on: { submit: async (ev) => {
    ev.preventDefault();
    err.replaceChildren();
    submit.disabled = true;
    try { await onSubmit(Object.fromEntries(new FormData(f)), f); } catch (e) { if (e.message !== "signed out") err.append(status("danger", e.message)); }
    submit.disabled = false;
  } } }, fields.map((x) => (x.nodeType ? x : field(x))), el("div", { class: "form-actions" }, submit, o.extra || null), err);
  return f;
}

/* ---------------------------------------------------------------- tables */
/** heads: strings or {label, num, actions}. rows: arrays of cell content. opts: empty (node or text), rowClass(i) */
export function table(heads, rows, opts) {
  const o = opts || {};
  if (!rows.length) return typeof o.empty === "object" && o.empty ? o.empty : emptyState(o.empty || "Nothing here yet.");
  const hs = heads.map((h) => (typeof h === "string" ? { label: h } : h));
  const cls = (h) => [h.num ? "num" : "", h.actions ? "actions" : ""].filter(Boolean).join(" ");
  return el("div", { class: "table-wrap" }, el("table", {},
    el("thead", {}, el("tr", {}, hs.map((h) => el("th", { scope: "col", class: cls(h) }, h.actions ? el("span", { class: "sr-only" }, "Actions") : h.label)))),
    el("tbody", {}, rows.map((r, i) => el("tr", { class: o.rowClass ? o.rowClass(i) : "" }, r.map((c, j) => el("td", { class: cls(hs[j] || {}), "data-label": (hs[j] || {}).actions ? null : (hs[j] || {}).label }, c)))))));
}
export function emptyState(text, action) {
  return el("div", { class: "empty" }, el("p", {}, text), action || null);
}
export function skeleton(lines) {
  return el("div", { class: "skeleton", "aria-busy": "true", "aria-label": "Loading" }, Array.from({ length: lines || 4 }, (_, i) => el("div", { class: "skeleton-line" + (i % 3 === 2 ? " short" : "") })));
}

/* ---------------------------------------------------------------- tabs */
/** items: [{id, icon, label}]. hrefFor(id) gives each tab its address: the selected tab lives in the URL. */
export function tabs(items, current, hrefFor, label) {
  return el("nav", { class: "tabs", "aria-label": label || "Sections" }, items.map((t) =>
    el("a", { href: hrefFor(t.id), class: "tab", "aria-current": t.id === current ? "page" : null }, icon(t.icon, 18), el("span", {}, t.label))));
}

/* ---------------------------------------------------------------- dialogs */
function openDialog(title, body, buildActions) {
  return new Promise((resolve) => {
    const titleId = nextId("dlg");
    const d = el("dialog", { class: "dialog", "aria-labelledby": titleId });
    let result = null;
    const done = (v) => { result = v; d.close(); };
    d.addEventListener("close", () => { d.remove(); resolve(result); });
    d.addEventListener("click", (ev) => { if (ev.target === d) d.close(); });
    add(d, [el("div", { class: "dialog-head" }, el("h2", { id: titleId }, title), button("x", "Close", () => d.close(), { bare: true })),
      el("div", { class: "dialog-body" }, body)]);
    add(d, [buildActions(done, d)]);
    document.body.append(d);
    d.showModal();
  });
}
/** Resolves true when confirmed. The safe choice (Cancel) has the focus. opts: icon, danger */
export function confirmDialog(title, body, confirmLabel, opts) {
  const o = opts || {};
  return openDialog(title, body, (done) => el("div", { class: "dialog-actions" },
    button("x", "Cancel", () => done(null), { attrs: { autofocus: true } }),
    button(o.icon || "check", confirmLabel, () => done(true), { variant: o.danger ? "danger-solid" : "primary" })));
}
/** A form in a dialog. Stays open and shows the error while onSubmit fails; resolves true after it succeeded. */
export function formDialog(title, intro, fields, submitLabel, onSubmit, opts) {
  const o = opts || {};
  return openDialog(title, null, (done, d) => {
    const cancel = button("x", "Cancel", () => done(null));
    const f = form(fields, submitLabel, async (v, fe) => { await onSubmit(v, fe); done(true); }, { icon: o.icon, extra: cancel });
    queueMicrotask(() => { const first = f.querySelector("input, select, textarea"); if (first) first.focus(); });
    add(d.querySelector(".dialog-body"), [intro, f]);
    return null;
  });
}
/** "Are you sure" for a destructive or disruptive action; runs fn when confirmed. */
export function sure(title, body, confirmLabel, fn, opts) {
  return act(async () => { if (await confirmDialog(title, body, confirmLabel, Object.assign({ danger: true }, opts || {}))) await fn(); });
}

/* ---------------------------------------------------------------- one-time secret */
export function secretBox(title, secret) {
  const box = el("section", { class: "secret", "aria-label": title }, el("h2", {}, title),
    el("p", {}, consequence("warning", "Shown only now."), " Copy it; it cannot be shown again."),
    el("div", { class: "copy-block" }, el("pre", {}, secret), copyButton(secret)),
    button("check", "Done", () => box.remove()));
  return box;
}

/* ---------------------------------------------------------------- menus (open on click, never on hover) */
export function menuButton(trigger, buildPanel, align) {
  const panel = el("div", { class: "menu " + (align || "left"), hidden: true });
  const wrap = el("div", { class: "menu-wrap" }, trigger, panel);
  trigger.setAttribute("aria-expanded", "false");
  trigger.setAttribute("aria-haspopup", "true");
  const close = (refocus) => {
    if (panel.hidden) return;
    panel.hidden = true; trigger.setAttribute("aria-expanded", "false");
    document.removeEventListener("click", outside, true); document.removeEventListener("keydown", key, true);
    if (refocus) trigger.focus();
  };
  const outside = (ev) => { if (!wrap.contains(ev.target)) close(false); };
  const key = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); close(true); } };
  trigger.addEventListener("click", () => {
    if (!panel.hidden) return close(false);
    fill(panel, buildPanel(() => close(false)));
    panel.hidden = false; trigger.setAttribute("aria-expanded", "true");
    document.addEventListener("click", outside, true); document.addEventListener("keydown", key, true);
  });
  panel.addEventListener("click", (ev) => { if (ev.target.closest("a")) close(false); });
  wrap.addEventListener("focusout", (ev) => { if (ev.relatedTarget && !wrap.contains(ev.relatedTarget)) close(false); });
  return wrap;
}

/* ---------------------------------------------------------------- cards (section 3.4) */
function hash(s) { let h = 0; for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0; return h; }
export function initials(name) {
  const parts = String(name).split(/[^A-Za-z0-9]+/).filter(Boolean);
  const two = parts.length > 1 ? parts[0][0] + parts[1][0] : (parts[0] || "?").slice(0, 2);
  return two.toUpperCase();
}
/** o: {href, name, sub, description, badges (nodes), footer (nodes)} */
export function card(o) {
  return el("article", { class: "card" },
    el("div", { class: "card-cover a" + (hash(o.name) % 4), "aria-hidden": "true" }, el("span", { class: "card-initials" }, initials(o.name))),
    el("div", { class: "card-body" }, el("h2", { class: "card-title" }, el("a", { href: o.href }, o.name)),
      o.sub ? el("p", { class: "card-sub" }, o.sub) : null, o.description ? el("p", { class: "card-desc" }, o.description) : null,
      o.badges ? el("div", { class: "card-badges" }, o.badges) : null),
    o.footer ? el("div", { class: "card-footer" }, o.footer) : null);
}
export const cardGrid = (...cards) => el("div", { class: "card-grid" }, cards);

/* ---------------------------------------------------------------- definition rows and sections */
export const section = (title, ...kids) => el("section", { class: "section" }, title ? el("h2", {}, title) : null, kids);
export const panel = (title, ...kids) => el("section", { class: "panel" }, title ? el("h2", {}, title) : null, kids);
export function chip(iconName, ...text) { return el("span", { class: "chip" }, icon(iconName), el("span", {}, text)); }
