// Caps on a choice card (spec 8.3 "Caps on a card", mockup
// CapsEditor.dc.html; signed pace: SignedPace.html): one box per window
// position; focusing a box opens the one editing frame on the page (window
// label, the sentence "Cap at 90%" with only the number editable, % /
// time-pace switch, trash, drag bar and its caption). Edits apply on
// Enter, on leaving the frame and on the bar's release, as one choice.set
// field=cap; a refusal reverts.
import { h, clear, svg, trashIcon } from "./dom.js";
import { store } from "./api.js";
import { maxText } from "./maxused.js";

// Drawn bar width, px: the editor is as wide as "Cap at time elapsed + 50%"
// and no more (owner, 2026-10-24), and the bar fills it. app.css's .cap-bar
// and .cap-edit widths follow it.
const BAR = 196;
// The bar's fill is an illustration with fixed values, not the account's
// readings (owner, 2026-10-23): token usage in fixed mode, time elapsed in
// pace mode. ELAPSED also sets the pace geometry.
const USED = 33; // fixed mode's fill (%)
const ELAPSED = 50; // pace mode's fill (%)
// Pace N is signed: the cap sits N points ahead of (N > 0) or behind
// (N < 0) time elapsed. Owner, 2026-11-01: −50…+50, continuous, including
// 0. With ELAPSED at 50 the bar covers exactly that range.
const PACE_MIN = -50;
const PACE_MAX = 50;
const THUMB = 14; // width of the overlaid range's thumb (.cap-range)
// Owner ruling 2026-10-23 (round 3): a typed or dragged cap is bounded to
// its kind's range, fixed 0–100 and pace PACE_MIN…PACE_MAX (owner,
// 2026-11-01); the server refuses the rest.
const RANGE = { fixed: [0, 100], pace: [PACE_MIN, PACE_MAX] };
// Owner ruling 2026-10-23 (round 3): what a switch to the kind that is not
// stored shows.
const SWITCHED = { fixed: 90, pace: 5 };
const NUMBER = /^-?\d+(\.\d+)?$/;
const UNSIGNED = /^\d+(\.\d+)?$/;
// A pace element as written: "pace", a sign (ASCII, or U+2212 as the
// sentence shows it), whole digits.
const PACE = /^pace([+\-\u2212])(\d+)$/;
const MINUS = "\u2212"; // the sentence's minus sign

// ---------- values (pure) ----------

function clamp(n, lo, hi) {
  return Math.min(hi, Math.max(lo, n));
}

// signOf is the sign the sentence shows for n: 0 reads +.
function signOf(n) {
  return n < 0 ? -1 : 1;
}

// bound puts n in kind's range; pace N is a whole number, rounded away
// from 0 alike on both sides (12.5 → 13, −12.5 → −13), and never −0.
function bound(kind, n) {
  const [lo, hi] = RANGE[kind];
  const v = kind === "pace" ? signOf(n) * Math.round(Math.abs(n)) : n;
  return clamp(v, lo, hi) + 0;
}

// readCap reads 90, 90%, pace+10, pace-10 or pace−10 (U+2212), each with
// an optional % (any case, spaces around), as written: {kind:
// "fixed"|"pace", n} with pace n signed, {kind: "empty"} or {kind: "bad",
// raw}. pace-0 reads 0.
function readCap(text) {
  const raw = String(text).trim();
  if (raw === "") return { kind: "empty" };
  let t = raw.toLowerCase();
  if (t.endsWith("%")) t = t.slice(0, -1).trim();
  const m = PACE.exec(t);
  if (m) return { kind: "pace", n: (m[1] === "+" ? 1 : -1) * Number(m[2]) + 0 };
  return NUMBER.test(t) ? { kind: "fixed", n: Number(t) } : { kind: "bad", raw };
}

// parseCap reads a cap text like readCap, with the number bounded to its
// kind's range (120 → 100, pace+70 → pace+50, pace-70 → pace-50).
export function parseCap(text) {
  const p = readCap(text);
  return p.kind === "fixed" || p.kind === "pace" ? { kind: p.kind, n: bound(p.kind, p.n) } : p;
}

// splitSign reads a leading sign off pace text: + sets +, - or − (U+2212)
// sets −, none keeps sign. It returns [sign, the text after the sign].
function splitSign(text, sign) {
  const t = String(text).trim();
  const c = t.charAt(0);
  if (c === "+") return [1, t.slice(1)];
  if (c === "-" || c === MINUS) return [-1, t.slice(1)];
  return [sign, t];
}

// boundNumber reads the frame's number box for kind: the number (an
// optional % after it) bounded to the kind's range, or null when it is not
// a number (the box then reverts). A pace number takes its sign from a
// leading + / - / − (U+2212), else keeps sign, the one the sentence shows
// (owner-approved typing rule, 2026-11-01).
export function boundNumber(text, kind, sign = 1) {
  sign = sign ?? 1;
  let t = String(text).trim();
  if (t.endsWith("%")) t = t.slice(0, -1).trim();
  if (kind !== "pace") return NUMBER.test(t) ? bound(kind, Number(t)) : null;
  const [s, rest] = splitSign(t, sign);
  const d = rest.trim();
  return UNSIGNED.test(d) ? bound(kind, s * Number(d)) : null;
}

// capText shows one config cap element as written plus %: 90 → "90%",
// "pace+10" → "pace+10%", "pace-10" → "pace-10%".
export function capText(v) {
  return typeof v === "number" || /^pace[+-]/.test(String(v)) ? `${v}%` : String(v);
}

// elementOf reads one config cap element as stored (a hand-written pace+60
// stays 60: the page shows what is in effect); null when it is neither form.
export function elementOf(v) {
  if (typeof v === "number") return { kind: "fixed", n: v };
  const p = readCap(String(v));
  return p.kind === "pace" ? p : null;
}

// capArg is the wire value for a parsed box: a number, "pace+N" (N ≥ 0),
// "pace-N" (N > 0), or the text as typed (the server refuses it with its
// reason).
export function capArg(p) {
  if (p.kind === "fixed") return p.n;
  if (p.kind === "pace") return p.n < 0 ? `pace-${-p.n}` : `pace+${p.n + 0}`;
  return p.raw;
}

// The cap array runs from the shortest window up. Owner ruling 2026-10-23
// (round 5): an element is a number, "pace±N" or "default" (the position
// uses the Global default cap); positions past its end use it too, and
// trailing "default" elements are dropped when writing.
const DEFAULT = "default";

// isSet says a cap element is set (a number or pace±N), not the default
// (a "default" element, or a position past the array's end).
export function isSet(v) {
  return v !== undefined && v !== DEFAULT;
}

// trimmed drops trailing "default" elements.
function trimmed(cap) {
  let n = cap.length;
  while (n > 0 && !isSet(cap[n - 1])) n--;
  return cap.slice(0, n);
}

// writeCap is cap with position pos set to value, any gap before it filled
// with "default"; null makes a set position the default. Trailing defaults
// are dropped. null when nothing changes (nothing to send).
export function writeCap(cap, pos, value) {
  if (!Number.isInteger(pos) || pos < 0) return null;
  if (value === null && !isSet(cap[pos])) return null;
  const out = cap.slice();
  while (out.length < pos) out.push(DEFAULT);
  out[pos] = value === null ? DEFAULT : value;
  return trimmed(out);
}

// trashAction is what trash does on position pos: "default" (a set one
// becomes the default), "discard" (a default box holding a value typed but
// not yet saved: trash puts the default back) or null (nothing to do: the
// editor shows no trash). drafted says the box holds such a value (typed,
// or sent and not yet answered). Remove all caps, not trash, uncaps.
export function trashAction(cap, pos, drafted = false) {
  if (isSet(cap[pos])) return "default";
  return drafted ? "discard" : null;
}

// switchKind is what the frame shows after a switch to kind: the stored
// value when stored is of that kind, else 90 (fixed) or pace+5.
export function switchKind(kind, stored) {
  return stored.kind === kind ? stored : { kind, n: SWITCHED[kind] };
}

// previewOf is what the bar shows while the number box holds text in mode
// kind (sign: the sentence's, for a bare pace number): the typed number
// bounded, else what a switch to kind shows.
export function previewOf(kind, text, stored, sign = 1) {
  const n = boundNumber(text, kind, sign);
  return { kind, n: n !== null ? n : bound(kind, switchKind(kind, stored).n) };
}

// lineParts is the frame's sentence around the number. For pace the sign
// is prose before the box, which holds |N|: "+" for n ≥ 0 (0 reads + 0),
// "−" (U+2212) for n < 0.
export function lineParts(kind, n = 0) {
  if (kind !== "pace") return ["Cap at ", "%"];
  return [`Cap at time elapsed ${n < 0 ? MINUS : "+"} `, "%"];
}

export function capLine(shown) {
  const [pre, post] = lineParts(shown.kind, shown.n);
  return `${pre}${shown.kind === "pace" ? Math.abs(shown.n) : shown.n}${post}`;
}

// barGeometry places the line: x is its centre on the bar (px); left and
// width place the overlaid range so its thumb centre meets x at every value.
// Pace N sits at the elapsed mark + N; the range runs from PACE_MIN to
// PACE_MAX, which with ELAPSED at 50 is the whole bar.
export function barGeometry(shown) {
  if (shown.kind === "pace") {
    const v = clamp(shown.n, PACE_MIN, PACE_MAX);
    const start = (BAR * (ELAPSED + PACE_MIN)) / 100;
    const span = (BAR * (PACE_MAX - PACE_MIN)) / 100;
    return { x: (BAR * (ELAPSED + v)) / 100, left: start - THUMB / 2, width: span + THUMB,
      range: { min: PACE_MIN, max: PACE_MAX, value: Math.round(v) + 0 } };
  }
  const v = clamp(shown.n, 0, 100);
  return { x: (BAR * v) / 100, left: -THUMB / 2, width: BAR + THUMB,
    range: { min: 0, max: 100, value: Math.round(v) } };
}

// scaleText names what the bar's fill stands for in mode kind, as an
// example (owner, 2026-11-01).
export function scaleText(kind) {
  return kind === "pace" ? `Example \u2014 time elapsed: ${ELAPSED}%` : `Example \u2014 token usage: ${USED}%`;
}

// positions lists the boxes: one per window label when the account has a
// stored reading, else the configured positions numbered (at least one; a
// model's cap count is fixed, so nothing adds a position: owner,
// 2026-10-23). A hand-written cap longer than the labels keeps a numbered
// box per extra value. explicit: the position is set. Every box is editable.
export function positions(cap, labels) {
  const named = Array.isArray(labels) && labels.length > 0;
  const n = named ? Math.max(labels.length, cap.length) : Math.max(cap.length, 1);
  return Array.from({ length: n }, (_, i) => ({
    label: named && i < labels.length ? labels[i] : String(i + 1), explicit: isSet(cap[i]) }));
}

// ---------- state that survives repaints ----------

// edit is the open frame: {key, pos, kind, text, sign}; kind, text and
// sign are the mode, the number box's text (for pace, |N| without a sign)
// and the sign the sentence shows (1 or -1, pace only), all null while it
// shows the stored (or pending) value. One per page.
let edit = null;
// pending: pendKey(card key, position) → text shown while its op is in
// flight.
const pending = new Map();
// mounts: card key → {container, ctx} as last rendered.
const mounts = new Map();
// Cap ops run one after another, each built from the card as the previous
// one left it, so a quick second edit never carries a stale expect.
let chain = Promise.resolve();
// busy: card key → ops queued or in flight for it (kept through pruning).
const busy = new Map();
let pruning = false;

function cardKey(ctx) {
  return `${ctx.profile}\u0000${ctx.index}`;
}

function boxKey(ctx, p) {
  return `c${ctx.index}-cap${p}`;
}

function pendKey(key, p) {
  return `${key}\u0001${p}`;
}

function isOpen(key, p) {
  return edit !== null && edit.key === key && edit.pos === p;
}

function defaultCap() {
  return store.state ? store.state.default_cap : 95;
}

function storedText(ctx, p) {
  const v = ctx.choice.cap[p];
  return isSet(v) ? capText(v) : `${defaultCap()}%`;
}

function boxText(ctx, p) {
  const t = pending.get(pendKey(cardKey(ctx), p));
  return t !== undefined ? t : storedText(ctx, p);
}

// baseOf is the value a box stands for: its pending text, else the stored
// element as it is, else the default cap.
function baseOf(ctx, p) {
  const t = pending.get(pendKey(cardKey(ctx), p));
  const v = t !== undefined ? parseCap(t) : null;
  if (v && (v.kind === "fixed" || v.kind === "pace")) return v;
  const cap = ctx.choice.cap;
  return (isSet(cap[p]) && elementOf(cap[p])) || { kind: "fixed", n: defaultCap() };
}

// numberText is what the number box shows for value v: for pace |N|,
// the sign being the sentence's.
function numberText(v) {
  return String(v.kind === "pace" ? Math.abs(v.n) : v.n);
}

// frameKind, frameText and frameSign are what the open frame shows.
function frameKind(ctx, p) {
  return edit.kind !== null ? edit.kind : baseOf(ctx, p).kind;
}

function frameText(ctx, p) {
  return edit.text !== null ? edit.text : numberText(baseOf(ctx, p));
}

function frameSign(ctx, p) {
  return edit.sign !== null ? edit.sign : signOf(baseOf(ctx, p).n);
}

// setDraft records the frame's mode, text and sign. On a set box, its
// stored value leaves nothing to apply. A default box keeps any draft, even
// the default's own value: once touched it is a customized cap (owner,
// 2026-10-24).
function setDraft(ctx, p, kind, text, sign) {
  const b = baseOf(ctx, p);
  const same = isSet(ctx.choice.cap[p]) && kind === b.kind && text === numberText(b) &&
    (kind !== "pace" || sign === signOf(b.n));
  edit.kind = same ? null : kind;
  edit.text = same ? null : text;
  edit.sign = same ? null : sign;
}

// ---------- applying ----------

function enqueue(key, fn) {
  busy.set(key, (busy.get(key) || 0) + 1);
  chain = chain.then(fn).catch(() => {}).finally(() => {
    const n = busy.get(key) - 1;
    if (n > 0) busy.set(key, n);
    else busy.delete(key);
  });
  return chain;
}

function liveCtx(key) {
  const m = mounts.get(key);
  return m ? m.ctx : null;
}

// setCap sends choice.set of the card's cap through ctx.set (profiles.js),
// which shows it until answered and builds the op when its turn comes.
function setCap(ctx, value) {
  return ctx.set("cap", value);
}

// unpend drops the pending text of a box unless a later edit replaced it.
function unpend(key, p, text) {
  const k = pendKey(key, p);
  if (pending.get(k) === text) pending.delete(k);
}

async function send(key, p, value, text) {
  const r = await setCap(liveCtx(key), value);
  unpend(key, p, text);
  rerender(key);
  return r;
}

// apply saves the frame's draft (kind, text, sign) into position p: a
// number out of range is saved bounded; text that is not a number, or the
// value the box already stands for, sends nothing (the box shows that
// value).
function apply(key, p, kind, text, sign) {
  const ctx = liveCtx(key);
  const n = ctx ? boundNumber(text, kind, sign) : null;
  if (n === null) return;
  const b = baseOf(ctx, p);
  if (!isSet(ctx.choice.cap[p]) || kind !== b.kind || n !== b.n) commit(key, p, { kind, n });
}

// commit sends value ({kind, n}) for position p; the box shows it until
// the op is answered.
function commit(key, p, value) {
  const text = capText(capArg(value));
  pending.set(pendKey(key, p), text);
  enqueue(key, () => {
    const now = liveCtx(key);
    if (!now) return unpend(key, p, text); // the card is gone
    const cap = now.choice.cap || [];
    const next = writeCap(cap, p, capArg(value));
    if (next !== null && JSON.stringify(next) !== JSON.stringify(cap)) return send(key, p, next, text);
    unpend(key, p, text);
    rerender(key);
    return null;
  });
}

// drafted says box p holds a value not yet in the stored cap: typed in
// the open frame, or sent and not yet answered.
function drafted(key, p) {
  return (isOpen(key, p) && edit.text !== null) || pending.has(pendKey(key, p));
}

// trashNow applies trash on position p to the card as it stands when its
// turn comes: a value sent before it has been saved by then, and a typed
// one that was never sent leaves nothing to remove.
function trashNow(key, p) {
  const ctx = liveCtx(key);
  const cap = ctx ? ctx.choice.cap : null;
  const act = cap === null ? null : trashAction(cap, p);
  if (act === null) {
    rerender(key);
    return null;
  }
  return send(key, p, writeCap(cap, p, null), undefined);
}

// focusCard puts focus on the card when the control that had it is gone.
function focusCard(container) {
  const a = document.activeElement;
  if (a && a !== document.body && a.isConnected) return;
  const card = container.isConnected ? container.closest(".p-card") : null;
  if (card) card.focus();
}

// trash closes the frame (focus goes to the card) and applies.
function trash(key, p) {
  const m = mounts.get(key);
  edit = null;
  const card = m.container.closest(".p-card");
  if (card) card.focus();
  rerender(key);
  enqueue(key, () => trashNow(key, p));
}

// settle applies the open frame's draft and shows what was saved (or, for
// text that is not a number, the stored value again).
function settle() {
  const e = edit;
  if (!e || e.text === null) return;
  const { kind, text, sign } = e;
  e.kind = null;
  e.text = null;
  e.sign = null;
  apply(e.key, e.pos, kind, text, sign);
}

// leave closes the open frame and applies its draft.
function leave() {
  const key = edit.key;
  settle();
  edit = null;
  rerender(key);
}

function openBox(ctx, p) {
  const key = cardKey(ctx);
  if (isOpen(key, p)) return;
  if (edit) leave();
  edit = { key, pos: p, kind: null, text: null, sign: null };
  rerender(key, boxKey(ctx, p));
  // The editor floats below the box's top, past the card: show all of it.
  const m = mounts.get(key);
  const f = m && m.container.querySelector(".cap-edit");
  if (f) f.scrollIntoView({ block: "nearest" });
}

// afterLeave runs once focus has settled outside a frame: it closes the
// frame unless focus is back inside it (a repaint rebuilds the frame and
// profiles.js refocuses it) or another box took over.
function afterLeave(key, p) {
  setTimeout(() => {
    if (!isOpen(key, p)) return;
    const m = mounts.get(key);
    const frame = m && m.container.isConnected ? m.container.querySelector(".cap-edit") : null;
    if (frame && frame.contains(document.activeElement)) return;
    leave();
  }, 0);
}

// ---------- drawing ----------

// timeIcon is the time button's glyph, a clock followed by » (owner,
// 2026-11-01; SignedPace.html), px tall: 16 in the switch, 13 above the
// bar.
function timeIcon(px) {
  return svg(px, "0 0 19 16", { width: (px * 19) / 16, height: px, "stroke-width": "1.4",
    "stroke-linecap": "round", "stroke-linejoin": "round" },
  ["circle", { cx: 6.6, cy: 8.5, r: 5.3 }], ["path", { d: "M6.6 5.7v2.8l1.7 1.1" }],
  ["path", { d: "M13.2 5.6l2.3 2.9-2.3 2.9M15.7 5.6l2.3 2.9-2.3 2.9", "stroke-width": "1.3" }]);
}

// place draws shown on the frame: switch state, the sentence's sign, fill,
// line, time icon, the range's span and value and the fill's caption.
function place(els, shown, sign) {
  const g = barGeometry(shown);
  const pace = shown.kind === "pace";
  els.bar.classList.toggle("is-pace", pace);
  els.pct.setAttribute("aria-pressed", String(!pace));
  els.pace.setAttribute("aria-pressed", String(pace));
  els.pre.data = lineParts(shown.kind, sign)[0];
  els.line.style.left = `${g.x - 1}px`;
  els.clock.style.left = `${g.x}px`; // .cap-clock centres itself on left
  els.fill.style.width = `${(BAR * (pace ? ELAPSED : USED)) / 100}px`;
  els.clock.hidden = !pace;
  const r = els.range;
  r.style.left = `${g.left}px`;
  r.style.width = `${g.width}px`;
  r.min = String(g.range.min);
  r.max = String(g.range.max);
  r.value = String(g.range.value);
  r.setAttribute("aria-label", pace ? `${capLabel(els.label)} relative to time elapsed` : capLabel(els.label));
  r.setAttribute("aria-valuetext", capLine(shown));
  els.scale.textContent = scaleText(shown.kind);
}

// fit sizes the number box to its text, so the sentence reads as one line.
function fit(input) {
  input.style.width = `${Math.max(1, input.value.length)}ch`;
}

// draft records text typed (or dragged) in the frame and redraws the
// sentence and the bar with it, bounded. For pace, sign is the dragged
// value's; when typed (sign null), a leading + / - / − moves into the
// sentence and out of the box, and a bare number keeps the sentence's sign.
function draft(ctx, p, els, text, sign = null) {
  const kind = frameKind(ctx, p);
  let t = text;
  let s = sign;
  if (kind === "pace" && s === null) [s, t] = splitSign(text, frameSign(ctx, p));
  setDraft(ctx, p, kind, t, s);
  els.input.value = t;
  fit(els.input);
  place(els, previewOf(kind, t, baseOf(ctx, p), s), s);
  trashState(ctx, p, els);
  els.isDefault.textContent = defaultNote(ctx, p);
}

// defaultNote ends the frame's line with " (default)" while box p stands
// for the default cap: not set, and nothing typed, switched or sent for it.
function defaultNote(ctx, p) {
  return !isSet(ctx.choice.cap[p]) && !drafted(cardKey(ctx), p) ? " (default)" : "";
}

// trashState shows the frame's trash by the box as it shows now, so
// typing a value into a default box shows it at once.
function trashState(ctx, p, els) {
  els.trash.hidden = trashAction(ctx.choice.cap, p, drafted(cardKey(ctx), p)) === null;
}

// keep stops a press on a frame button from taking focus from the value.
function keep(e) {
  e.preventDefault();
}

function switchRow(ctx, p, els) {
  const key = cardKey(ctx);
  const to = (kind) => {
    if (kind === frameKind(ctx, p)) return;
    const v = switchKind(kind, baseOf(ctx, p));
    setDraft(ctx, p, kind, numberText(v), signOf(v.n));
    rerender(key);
  };
  els.pct = h("button", { type: "button", class: "cap-sw", "data-key": `${boxKey(ctx, p)}-pct`,
    onMouseDown: keep, onClick: () => to("fixed") }, "%");
  els.pace = h("button", { type: "button", class: "cap-sw cap-sw-pace", "aria-label": "Time elapsed \u00b1 N",
    "data-key": `${boxKey(ctx, p)}-pace`, onMouseDown: keep, onClick: () => to("pace") }, timeIcon(16));
  els.trash = h("button", { type: "button", class: "btn btn-trash cap-trash",
    "aria-label": `Use default cap for ${els.label}`,
    "data-key": `${boxKey(ctx, p)}-trash`, onMouseDown: keep, onClick: () => trash(key, p) }, trashIcon());
  trashState(ctx, p, els);
  return h("div", { class: "cap-row" },
    h("div", { class: "cap-switch", role: "group", "aria-label": "Cap type" }, els.pct, els.pace), els.trash);
}

function bar(ctx, p, els) {
  const key = cardKey(ctx);
  els.fill = h("div", { class: "cap-fill" });
  els.line = h("div", { class: "cap-line" });
  els.clock = h("span", { class: "cap-clock", "aria-hidden": "true" }, timeIcon(13));
  // Release applies. change alone misses a drag that ends where it began
  // (no change event), which on a default box must still save it.
  const release = () => {
    if (!isOpen(key, p) || edit.text === null) return;
    settle();
    rerender(key);
  };
  els.range = h("input", { type: "range", class: "cap-range", step: "1", "data-key": `${boxKey(ctx, p)}-range`,
    // The dragged value is signed: the line's side of the time line sets
    // the sentence's sign.
    onInput: () => {
      const v = Number(els.range.value);
      draft(ctx, p, els, String(Math.abs(v)), signOf(v));
    },
    onChange: release, onPointerUp: release });
  els.bar = h("div", { class: "cap-bar" }, els.fill, els.line, els.clock, els.range);
  return els.bar;
}

// capLabel names a cap box: a window box "5h cap", a numbered one "Cap 1".
function capLabel(label) {
  return /^\d+$/.test(label) ? `Cap ${label}` : `${label} cap`;
}

// valueLine is the frame's second line, "Cap at 90%" or "Cap at time
// elapsed + 10%" / "− 10%", with only the number editable; the text before
// it is a node place() rewrites when the sign changes.
function valueLine(ctx, p, pos, els) {
  const key = cardKey(ctx);
  const [pre, post] = lineParts(frameKind(ctx, p), frameSign(ctx, p));
  els.pre = document.createTextNode(pre);
  els.input = h("input", { type: "text", inputmode: "decimal", class: "cap-edit-val",
    "aria-label": capLabel(pos.label), "data-key": boxKey(ctx, p), value: frameText(ctx, p),
    onInput: (e) => draft(ctx, p, els, e.target.value),
    onKeyDown: (e) => {
      if (e.key === "Enter") settle();
      if (e.key === "Escape") edit.kind = edit.text = edit.sign = null;
      if (e.key === "Enter" || e.key === "Escape") rerender(key);
    } });
  fit(els.input);
  els.isDefault = h("span", { class: "cap-edit-default" }, defaultNote(ctx, p));
  return h("div", { class: "cap-edit-line" }, els.pre, els.input, post, els.isDefault);
}

function frame(ctx, p, pos) {
  const key = cardKey(ctx);
  const els = { label: pos.label };
  els.scale = h("span", { class: "cap-scale" });
  // tabindex -1: a click on the frame's padding, bar or text keeps focus
  // inside it instead of moving it to body (which would close the frame).
  const el = h("div", { class: "cap-edit", tabindex: "-1", "data-key": `${boxKey(ctx, p)}-frame`,
    onFocusOut: () => afterLeave(key, p) },
    h("span", { class: "mono cap-edit-win" }, pos.label), valueLine(ctx, p, pos, els), switchRow(ctx, p, els),
    bar(ctx, p, els), els.scale);
  const sign = frameSign(ctx, p);
  place(els, previewOf(frameKind(ctx, p), frameText(ctx, p), baseOf(ctx, p), sign), sign);
  return el;
}

// ghost holds an open box's place in the row, so the editor floating over
// the card (owner, 2026-10-24) moves nothing and the card keeps its height.
// It is a picture of the box: not focusable, no data-key, hidden.
function ghost(ctx, p, pos) {
  const v = pos.explicit ? elementOf(ctx.choice.cap[p]) : null;
  return h("span", { class: ["cap-box", "cap-ghost", !pos.explicit && "is-default", v && v.kind === "pace" && "is-wide"],
    "aria-hidden": "true" },
  h("span", { class: "mono cap-win" }, pos.label), h("span", { class: "cap-val" }, boxText(ctx, p)));
}

// box draws a closed position: solid when set, dashed when it uses the
// default.
function box(ctx, p, pos) {
  const v = pos.explicit ? elementOf(ctx.choice.cap[p]) : null;
  return h("label", { class: ["cap-box", !pos.explicit && "is-default", v && v.kind === "pace" && "is-wide"] },
    h("span", { class: "mono cap-win" }, pos.label),
    h("input", { type: "text", class: "cap-val", "aria-label": capLabel(pos.label), "data-key": boxKey(ctx, p),
      value: boxText(ctx, p), onFocus: () => openBox(ctx, p) }));
}

function addCaps(ctx) {
  const key = cardKey(ctx);
  return h("button", { type: "button", class: "cap-addcaps", "aria-label": "Add caps",
    "data-key": `c${ctx.index}-addcaps`,
    onClick: () => enqueue(key, async () => {
      const now = liveCtx(key);
      if (!now) return;
      await setCap(now, []);
      focusCard(mounts.get(key).container); // the button is gone after a repaint
    }) }, "+ caps");
}

// noCaps makes the choice uncapped (cap: null), whatever its boxes hold.
function noCaps(ctx) {
  const key = cardKey(ctx);
  return h("button", { type: "button", class: "cap-nocaps", "data-key": `c${ctx.index}-nocaps`,
    onClick: () => enqueue(key, async () => {
      const now = liveCtx(key);
      if (!now) return;
      edit = null;
      await setCap(now, null);
      focusCard(mounts.get(key).container);
    }) }, "Remove all caps");
}

// ceilingNote says the choice's account has a usage ceiling (max_used),
// which holds the choice on top of its caps, or with none; null when the
// account has none.
function ceilingNote(c) {
  const accounts = store.state ? store.state.accounts || [] : [];
  const a = accounts.find((x) => x.name === c.account);
  if (!a || a.max_used === null || a.max_used === undefined) return null;
  return h("span", { class: "cap-ceiling" }, `Account max used ${maxText(a.max_used)}`);
}

function fill(container, ctx) {
  clear(container);
  const c = ctx.choice;
  const note = ceilingNote(c);
  container.classList.toggle("is-uncapped", c.cap === null);
  if (c.cap === null) {
    container.append(h("span", { class: "cap-none" }, "No cap"), ...(note ? [note] : []), addCaps(ctx));
    return;
  }
  const key = cardKey(ctx);
  const byModel = store.state && store.state.windows ? store.state.windows[c.account] : null;
  const labels = byModel ? byModel[c.model] : null;
  const list = positions(c.cap, labels);
  list.forEach((pos, p) => container.append(isOpen(key, p)
    ? h("div", { class: "cap-anchor" }, ghost(ctx, p, pos), frame(ctx, p, pos))
    : box(ctx, p, pos)));
  if (note) container.append(note);
  container.append(noCaps(ctx));
}

// rerender redraws one card's caps in place. Focus goes to the element
// with data-key want, else back to the element inside that had it.
function rerender(key, want) {
  const m = mounts.get(key);
  if (!m || !m.container.isConnected) return;
  const a = document.activeElement;
  const k = want || (a && m.container.contains(a) && a.dataset ? a.dataset.key : null);
  fill(m.container, m.ctx);
  const el = k ? [...m.container.querySelectorAll("[data-key]")].find((x) => x.dataset.key === k) : null;
  if (!el) return;
  el.focus();
  if (el.type === "text") el.setSelectionRange(el.value.length, el.value.length);
}

// renderCaps fills container with the card's cap boxes. ctx is
// {profile, index, choice}: profile is the profile's name, index the
// choice's position (0-based), choice the choice as rendered (sent as
// `expect` with every choice.* op).
export function renderCaps(container, ctx) {
  mounts.set(cardKey(ctx), { container, ctx });
  fill(container, ctx);
  if (!pruning) {
    pruning = true;
    queueMicrotask(prune);
  }
}

// prune runs once a repaint has rendered every card: it forgets the cards
// that were not rendered again (another profile selected, a choice gone),
// with their pending texts. A card with ops queued or
// the open frame is kept until those finish.
function prune() {
  pruning = false;
  for (const [key, m] of mounts) {
    if (m.container.isConnected || busy.has(key) || (edit && edit.key === key)) continue;
    mounts.delete(key);
    for (const k of pending.keys()) if (k.startsWith(`${key}\u0001`)) pending.delete(k);
  }
}
