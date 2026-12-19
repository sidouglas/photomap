"use strict";

const $ = (s) => document.querySelector(s);
const api = (p) => fetch(p).then((r) => r.json());
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

// transient status message (used to report failed writes)
function toast(msg) {
  let t = document.getElementById("toast");
  if (!t) { t = document.createElement("div"); t.id = "toast"; document.body.appendChild(t); }
  t.textContent = msg;
  t.classList.add("show");
  clearTimeout(t._h);
  t._h = setTimeout(() => t.classList.remove("show"), 2800);
}

const views = { timeline: $("#timeline"), map: $("#map"), albums: $("#albums") };
let mapInited = false;
const state = { album: null };

// ---- hash routing (shareable/linkable URLs) ----
//   #/           timeline        #/album/<id>   one album
//   #/map        map             #/photo/<id>   open an item (over the base view)
//   #/albums     album list
let currentBase = "timeline";
let baseHash = "#/";             // where closing the viewer returns to
let timelineItems = [];          // flat list backing prev/next in the timeline
let albumItems = [];             // ditto within an album

function activateView(v) {
  currentBase = v;
  document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.dataset.view === v));
  for (const k of Object.keys(views)) views[k].classList.toggle("hidden", k !== v);
  $("#toolbar").classList.toggle("hidden", v !== "timeline");
  if (v === "map") initMap();
  renderScrubber();
}

function route() {
  const parts = location.hash.replace(/^#\/?/, "").split("/").filter(Boolean);
  const [a, b] = parts;
  if (a === "photo" && b) {
    // Open the item over whatever base is showing (default: timeline on a cold link).
    if (!(lb.classList.contains("open") && currentItem && String(currentItem.id) === b)) {
      openItemById(b);
    }
    return;
  }
  if (lb.classList.contains("open")) closeLightboxUI();
  if (a === "map") activateView("map");
  else if (a === "album" && b) { activateView("albums"); openAlbum(b); }
  else if (a === "albums") { activateView("albums"); renderAlbumList(); }
  else if (a === "tag" && b) {
    activateView("timeline");
    $("#search").value = "tag:" + decodeURIComponent(b);
    resetTimeline();
  } else {
    activateView("timeline");
  }
  baseHash = location.hash || "#/";
}

document.querySelectorAll(".tab").forEach((t) =>
  t.addEventListener("click", () => {
    state.album = null;
    location.hash = t.dataset.view === "timeline" ? "#/" : "#/" + t.dataset.view;
  }));

// ---- shared helpers ----
function dayLabel(ts) {
  // ts is wall-clock pinned to UTC; render in UTC so the recorded time never shifts.
  return new Date(ts).toLocaleDateString(undefined, {
    weekday: "long", year: "numeric", month: "long", day: "numeric", timeZone: "UTC",
  });
}
function fmtDur(sec) {
  sec = Math.round(sec || 0);
  const m = Math.floor(sec / 60), s = sec % 60;
  return `${m}:${String(s).padStart(2, "0")}`;
}

function cell(it, ctx) {
  const c = document.createElement("div");
  c.className = "cell";
  const img = document.createElement("img");
  img.loading = "lazy";
  img.src = `/api/thumb/${it.id}`;
  const glyph = it.kind === "video" ? "&#9658;" : "&#9968;";
  img.onerror = () => { img.remove(); c.insertAdjacentHTML("afterbegin", `<div class="vid">${glyph}</div>`); };
  c.appendChild(img);

  if (it.kind === "video") {
    const d = document.createElement("div");
    d.className = "badge dur";
    d.textContent = (it.duration ? fmtDur(it.duration) : "") + " ▶";
    c.appendChild(d);
  }
  if (it.lat != null) {
    const b = document.createElement("div");
    b.className = "badge geo";
    b.textContent = "◉";
    c.appendChild(b);
  }
  if (ctx && ctx.onRemove) {
    const rm = document.createElement("div");
    rm.className = "badge rm";
    rm.textContent = "×";
    rm.title = "Remove from album";
    rm.style.cssText = "top:6px;right:6px;bottom:auto;font-size:14px;line-height:1";
    rm.addEventListener("click", (e) => { e.stopPropagation(); ctx.onRemove(it, c); });
    c.appendChild(rm);
  }
  c.addEventListener("click", () => openLightbox(it, ctx && ctx.list));
  return c;
}

// append date-grouped items into a container, continuing from a running group.
// base, when given, is the list offset of items[0]: each cell is tagged with
// its index (data-idx) so the timeline scrubber can tell where the view is.
function appendGrouped(container, items, groupRef, ctx, base) {
  const sentinel = container.querySelector("#sentinel");
  items.forEach((it, i) => {
    const k = dayLabel(it.taken_at);
    if (k !== groupRef.key) {
      groupRef.key = k;
      const group = document.createElement("div");
      group.className = "daygroup";
      group.dataset.key = k;
      group.innerHTML = `<h2>${k}</h2>`;
      groupRef.grid = document.createElement("div");
      groupRef.grid.className = "grid";
      group.appendChild(groupRef.grid);
      if (sentinel) container.insertBefore(group, sentinel);
      else container.appendChild(group);
    }
    const c = cell(it, ctx);
    if (base != null) c.dataset.idx = base + i;
    groupRef.grid.appendChild(c);
  });
}

// ---- timeline (filtered + paginated) ----
// The timeline renders a window [start, end) of the filtered list. It normally
// starts at 0 and grows downward; a scrubber jump restarts it at the chosen
// month, after which it grows in both directions as you scroll.
const PAGE = 200;
const tl = { start: 0, end: 0, loadingUp: false, loadingDown: false, done: false, group: { key: null, grid: null } };
let tlGen = 0; // bumped on every reset; in-flight loads from an older gen are discarded

function timelineParams() {
  const p = new URLSearchParams();
  const raw = $("#search").value.trim();
  const kind = $("#kindFilter").value;
  const tagMatch = raw.match(/^tag:(.+)$/i); // `tag:beach` filters by tag
  if (tagMatch) p.set("tag", tagMatch[1].trim());
  else if (raw) p.set("q", raw);
  if (kind) p.set("kind", kind);
  if ($("#geoFilter").checked) p.set("geo", "1");
  return p;
}

// Filter the timeline to a tag (shareable via #/tag/<name>).
function filterByTag(name) {
  closeLightboxUI();
  location.hash = `#/tag/${encodeURIComponent(name)}`;
}

// Reload the timeline from the top for the current filters (and the
// scrubber's month histogram with it).
function resetTimeline() {
  // Drop the old histogram first: its offsets don't apply to the new filter,
  // so the rail stays hidden (and can't jump) until the matching one arrives.
  Object.assign(scrub, { months: [], starts: [], total: 0, pinned: false });
  renderScrubber();
  loadMonths();
  startWindow(0);
}

function startWindow(offset) {
  tlGen++;
  Object.assign(tl, { start: offset, end: offset, loadingUp: false, loadingDown: false, done: false,
                      group: { key: null, grid: null } });
  timelineItems = [];
  views.timeline.innerHTML = `<div id="topSentinel"></div><div id="sentinel"></div>`;
  observeSentinels();
  loadMore();
}

async function loadMore() {
  if (tl.loadingDown || tl.done) return;
  const myGen = tlGen;
  tl.loadingDown = true;
  const p = timelineParams();
  p.set("limit", PAGE); p.set("offset", tl.end);
  let items;
  try {
    items = await api(`/api/media?${p}`);
  } catch {
    // Leave the window as is; the sentinel retries when it next comes into view.
    if (myGen === tlGen) tl.loadingDown = false;
    return;
  }
  if (myGen !== tlGen) return; // a newer reset superseded this load — discard it
  if (items.length < PAGE) tl.done = true;
  if (!items.length && tl.end === 0) {
    const q = $("#search").value.trim();
    views.timeline.innerHTML = `<div class="empty">${q ? "No matches." : "No media indexed yet.<br>Click <b>Scan</b> to index your library."}</div>`;
    return;
  }
  appendGrouped(views.timeline, items, tl.group, { list: timelineItems }, tl.end);
  tl.end += items.length;
  timelineItems.push(...items);
  tl.loadingDown = false;
  syncScrubber();
  recheckSentinels();
}

// Load the page above the window (after a jump) without moving what's on
// screen: measure the first rendered cell before and after, and scroll by the
// difference.
async function loadUp() {
  if (tl.loadingUp || tl.start === 0 || tl.end === tl.start) return;
  const myGen = tlGen;
  tl.loadingUp = true;
  const n = Math.min(PAGE, tl.start), offset = tl.start - n;
  const p = timelineParams();
  p.set("limit", n); p.set("offset", offset);
  let items;
  try {
    items = await api(`/api/media?${p}`);
  } catch {
    if (myGen === tlGen) tl.loadingUp = false; // retry when the sentinel is next reached
    return;
  }
  if (myGen !== tlGen) return;

  const anchor = views.timeline.querySelector(".cell");
  const before = anchor ? anchor.getBoundingClientRect().top : 0;
  const tmp = document.createElement("div");
  appendGrouped(tmp, items, { key: null, grid: null }, { list: timelineItems }, offset);
  const groups = [...tmp.children];
  const first = views.timeline.querySelector(".daygroup");
  const last = groups[groups.length - 1];
  if (first && last && last.dataset.key === first.dataset.key) {
    // Same day continues across the page boundary: merge into one group.
    first.querySelector(".grid").prepend(...last.querySelector(".grid").children);
    groups.pop();
  }
  $("#topSentinel").after(...groups);
  if (anchor) window.scrollBy(0, anchor.getBoundingClientRect().top - before);

  timelineItems.unshift(...items);
  tl.start = offset;
  tl.loadingUp = false;
  syncScrubber();
  recheckSentinels();
}

let io;
function observeSentinels() {
  if (io) io.disconnect();
  io = new IntersectionObserver((entries) => {
    for (const e of entries) if (e.isIntersecting) (e.target.id === "topSentinel" ? loadUp : loadMore)();
  }, { rootMargin: "600px" });
  for (const id of ["topSentinel", "sentinel"]) {
    const s = document.getElementById(id);
    if (s) io.observe(s);
  }
}

// The observer only fires on changes; after a load, a sentinel that is still
// within reach (short page, tall screen) needs a nudge.
function recheckSentinels() {
  const near = (el) => {
    if (!el) return false;
    const r = el.getBoundingClientRect();
    return r.bottom > -600 && r.top < innerHeight + 600;
  };
  if (near($("#topSentinel"))) loadUp();
  if (near($("#sentinel"))) loadMore();
}

// filter events (debounced search)
let searchTimer;
$("#search").addEventListener("input", () => { clearTimeout(searchTimer); searchTimer = setTimeout(resetTimeline, 250); });
$("#kindFilter").addEventListener("change", () => resetTimeline());
$("#geoFilter").addEventListener("change", () => resetTimeline());

// ---- timeline date scrubber ----
// A rail on the right maps the whole filtered list (not just what's loaded)
// onto its height, using per-month counts from /api/media/months. Position is
// by item index, so busy months get more rail. Drag/click/keys jump to a month.
const scrub = {
  el: $("#scrubber"),
  months: [],      // [{month:"2024-07", count}], newest first (list order)
  starts: [],      // starts[i] = list offset of months[i]'s first item
  total: 0,
  gen: 0,
  dragging: false,
  current: 0,      // index into months shown by the thumb
  pinned: false,   // after a jump, hold the chosen month until the user scrolls
  hideTimer: 0,
};

async function loadMonths() {
  const gen = ++scrub.gen;
  let months;
  try {
    months = await api(`/api/media/months?${timelineParams()}`);
  } catch {
    months = []; // the scrubber is optional; the timeline still works without it
  }
  if (gen !== scrub.gen) return;
  scrub.months = months;
  scrub.starts = [];
  let n = 0;
  for (const m of months) { scrub.starts.push(n); n += m.count; }
  scrub.total = n;
  renderScrubber();
}

const monthLabel = (m) => new Date(`${m}-01T00:00:00Z`).toLocaleDateString(undefined, { month: "long", year: "numeric", timeZone: "UTC" });

// month index containing list offset idx (binary search over starts)
function monthAt(idx) {
  let lo = 0, hi = scrub.starts.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (scrub.starts[mid] <= idx) lo = mid; else hi = mid - 1;
  }
  return lo;
}

// rail geometry: y (px within the track) ↔ fraction of the list
const TRACK_PAD = 14;
function trackHeight() { return Math.max(1, scrub.el.clientHeight - 2 * TRACK_PAD); }
function yOf(idx) { return TRACK_PAD + (idx / Math.max(1, scrub.total)) * trackHeight(); }
function monthAtY(clientY) {
  const r = scrub.el.getBoundingClientRect();
  const f = Math.min(1, Math.max(0, (clientY - r.top - TRACK_PAD) / trackHeight()));
  return monthAt(Math.min(scrub.total - 1, Math.floor(f * scrub.total)));
}

function scrubberVisible() {
  return currentBase === "timeline" && scrub.months.length > 1;
}

function renderScrubber() {
  const show = scrubberVisible();
  scrub.el.classList.toggle("hidden", !show);
  document.body.classList.toggle("has-scrubber", show);
  if (!show) return;
  // Sit below the sticky header + toolbar (the toolbar wraps on narrow screens).
  scrub.el.style.top = `${$("#toolbar").getBoundingClientRect().bottom}px`;
  // Labels where each year starts (its newest month, as the list runs newest
  // first). A short range gets month labels too. When labels would collide,
  // busier years win; a year that loses its label keeps a dot.
  const years = new Set(scrub.months.map((m) => m.month.slice(0, 4)));
  const byMonth = years.size <= 2;
  const yearCount = {};
  for (const m of scrub.months) yearCount[m.month.slice(0, 4)] = (yearCount[m.month.slice(0, 4)] || 0) + m.count;
  const cands = [];
  scrub.months.forEach((m, i) => {
    const year = m.month.slice(0, 4);
    const yearStart = i === 0 || scrub.months[i - 1].month.slice(0, 4) !== year;
    if (!yearStart && !byMonth) return;
    const text = yearStart ? year
      : new Date(`${m.month}-01T00:00:00Z`).toLocaleDateString(undefined, { month: "short", timeZone: "UTC" });
    cands.push({ y: yOf(scrub.starts[i]), text, yearStart, weight: yearStart ? 1e9 + yearCount[year] : m.count });
  });
  const placed = [];
  const marks = scrub.el.querySelector(".sc-years");
  marks.innerHTML = "";
  for (const c of cands.sort((a, b) => b.weight - a.weight)) {
    const mark = document.createElement("div");
    if (placed.every((y) => Math.abs(y - c.y) >= 16)) {
      mark.className = c.yearStart ? "sc-year" : "sc-year sc-month";
      mark.textContent = c.text;
      placed.push(c.y);
    } else if (c.yearStart) mark.className = "sc-dot";
    else continue;
    mark.style.top = `${c.y}px`;
    marks.appendChild(mark);
  }
  scrub.el.setAttribute("aria-valuemax", String(scrub.months.length - 1));
  syncScrubber();
}

// list offset of the first cell at the top of the viewport. A sliver of the
// previous row peeking under the toolbar doesn't count, so after a jump the
// rail reads the month that's actually on screen.
function topIndex() {
  const viewTop = $("#toolbar").getBoundingClientRect().bottom + 40;
  const below = (el) => el.getBoundingClientRect().bottom > viewTop;
  const firstBelow = (els) => { // els are in document order; binary search
    let lo = 0, hi = els.length - 1;
    while (lo < hi) { const mid = (lo + hi) >> 1; if (below(els[mid])) hi = mid; else lo = mid + 1; }
    return els[lo];
  };
  const groups = views.timeline.querySelectorAll(".daygroup");
  if (!groups.length) return tl.start;
  const cells = firstBelow(groups).querySelectorAll(".cell");
  const c = cells.length ? firstBelow(cells) : null;
  return c ? Number(c.dataset.idx) : tl.start;
}

// Move the thumb to where the view is (unless the user is dragging it).
function syncScrubber() {
  if (!scrubberVisible() || scrub.dragging || scrub.pinned) return;
  const idx = topIndex();
  scrub.current = monthAt(idx);
  scrub.el.querySelector(".sc-thumb").style.top = `${yOf(idx)}px`;
  scrub.el.setAttribute("aria-valuenow", String(scrub.current));
  scrub.el.setAttribute("aria-valuetext", monthLabel(scrub.months[scrub.current].month));
}

function showBubble(monthIdx, y, sticky) {
  const b = scrub.el.querySelector(".sc-bubble");
  b.textContent = monthLabel(scrub.months[monthIdx].month);
  b.style.top = `${y}px`;
  b.classList.add("show");
  clearTimeout(scrub.hideTimer);
  if (!sticky) scrub.hideTimer = setTimeout(() => b.classList.remove("show"), 900);
}
function hideBubble() { scrub.el.querySelector(".sc-bubble").classList.remove("show"); }

// Jump so month i is at the top: scroll within the loaded window if it's
// there, otherwise restart the window at that month's offset.
function jumpToMonth(i) {
  if (!(i >= 0 && i < scrub.months.length)) return;
  const offset = scrub.starts[i];
  scrub.current = i;
  // Near the end of the list the page may not scroll far enough to put the
  // month at the top; keep showing the chosen month rather than snapping back.
  scrub.pinned = true;
  scrub.el.querySelector(".sc-thumb").style.top = `${yOf(offset)}px`;
  scrub.el.setAttribute("aria-valuenow", String(i));
  scrub.el.setAttribute("aria-valuetext", monthLabel(scrub.months[i].month));
  const top = $("#toolbar").getBoundingClientRect().bottom;
  const cellEl = views.timeline.querySelector(`.cell[data-idx="${offset}"]`);
  if (cellEl) {
    const group = cellEl.closest(".daygroup"); // a month's first item starts its day group
    window.scrollTo(0, window.scrollY + group.getBoundingClientRect().top - top);
  } else {
    window.scrollTo(0, 0);
    startWindow(offset);
  }
}

scrub.el.addEventListener("pointerdown", (e) => {
  if (e.button !== 0) return;
  e.preventDefault();
  scrub.dragging = true;
  scrub.el.setPointerCapture(e.pointerId);
  scrub.el.classList.add("dragging");
  scrubTo(e.clientY);
});
// y within the rail for a pointer position, clamped to the track
function railY(clientY) {
  const r = scrub.el.getBoundingClientRect();
  return Math.min(TRACK_PAD + trackHeight(), Math.max(TRACK_PAD, clientY - r.top));
}
scrub.el.addEventListener("pointermove", (e) => {
  if (scrub.dragging) { scrubTo(e.clientY); return; }
  // Hover follows the pointer; the bubble names the month under it.
  const hover = scrub.el.querySelector(".sc-hover");
  hover.style.top = `${railY(e.clientY)}px`;
  hover.classList.add("show");
  showBubble(monthAtY(e.clientY), railY(e.clientY), true);
});
scrub.el.addEventListener("pointerleave", () => {
  if (scrub.dragging) return;
  scrub.el.querySelector(".sc-hover").classList.remove("show");
  hideBubble();
});
function scrubTo(clientY) {
  const i = monthAtY(clientY);
  scrub.current = i;
  const y = railY(clientY);
  scrub.el.querySelector(".sc-thumb").style.top = `${y}px`;
  showBubble(i, y, true);
}
function endDrag(e) {
  if (!scrub.dragging) return;
  scrub.dragging = false;
  scrub.el.classList.remove("dragging");
  if (e.type === "pointerup") jumpToMonth(monthAtY(e.clientY));
  scrub.el.querySelector(".sc-hover").classList.remove("show");
  showBubble(scrub.current, yOf(scrub.starts[scrub.current]), false);
}
scrub.el.addEventListener("pointerup", endDrag);
scrub.el.addEventListener("pointercancel", endDrag);

// Keyboard: ↑/↓ a month, PageUp/PageDown a year, Home/End the ends.
scrub.el.addEventListener("keydown", (e) => {
  const n = scrub.months.length;
  if (!n) return;
  let i = scrub.current;
  const yearOf = (k) => scrub.months[k].month.slice(0, 4);
  switch (e.key) {
    case "ArrowUp": i = Math.max(0, i - 1); break;
    case "ArrowDown": i = Math.min(n - 1, i + 1); break;
    case "Home": i = 0; break;
    case "End": i = n - 1; break;
    case "PageUp": { // start of this year, or of the next-newer year if already there
      const startOfYear = (k) => { const y = yearOf(k); while (k > 0 && yearOf(k - 1) === y) k--; return k; };
      const j = startOfYear(i);
      i = j < i || i === 0 ? j : startOfYear(i - 1);
      break;
    }
    case "PageDown": { // newest month of the next-older year
      const y = yearOf(i);
      while (i < n - 1 && yearOf(i) === y) i++;
      break;
    }
    default: return;
  }
  e.preventDefault();
  jumpToMonth(i);
  showBubble(i, yOf(scrub.starts[i]), false);
});

// The user scrolling (rather than our own scrollTo) releases a jump's pin.
const unpin = () => { scrub.pinned = false; };
window.addEventListener("wheel", unpin, { passive: true });
window.addEventListener("touchmove", unpin, { passive: true });
window.addEventListener("keydown", (e) => {
  if (e.target !== scrub.el && ["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) unpin();
});
document.addEventListener("pointerdown", (e) => { if (!scrub.el.contains(e.target)) unpin(); });

let scrollRaf = 0;
window.addEventListener("scroll", () => {
  if (scrollRaf || !scrubberVisible() || scrub.pinned) return;
  scrollRaf = requestAnimationFrame(() => {
    scrollRaf = 0;
    syncScrubber();
    if (!scrub.dragging) showBubble(scrub.current, yOf(topIndex()), false);
  });
}, { passive: true });
window.addEventListener("resize", () => renderScrubber());

// ---- albums ----
// Bumped by each album-view render; a render whose fetch is overtaken by a
// newer one (list vs. a single album) drops its stale result.
let albumsGen = 0;

async function renderAlbumList() {
  const gen = ++albumsGen;
  state.album = null;
  const el = views.albums;
  const albums = await api("/api/albums");
  if (gen !== albumsGen) return;
  el.innerHTML = `
    <div class="albHeader">
      <h2>Albums</h2>
      <input id="newAlbumName" placeholder="New album name…" autocomplete="off"
             style="background:var(--bg);color:var(--fg);border:1px solid var(--line);border-radius:8px;padding:6px 10px;">
      <button class="btn" id="newAlbumBtn">Create</button>
    </div>
    <div class="albGrid" id="albGrid"></div>`;
  const createBtn = el.querySelector("#newAlbumBtn");
  const nameInput = el.querySelector("#newAlbumName");
  const create = async () => {
    const name = nameInput.value.trim();
    if (!name) return;
    await fetch("/api/albums", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }) });
    renderAlbumList();
  };
  createBtn.onclick = create;
  nameInput.addEventListener("keydown", (e) => { if (e.key === "Enter") create(); });

  const grid = el.querySelector("#albGrid");
  if (!albums.length) {
    grid.innerHTML = `<div class="empty" style="margin-top:6vh">No albums yet. Name one above, then add photos from the viewer.</div>`;
    return;
  }
  for (const a of albums) {
    const card = document.createElement("div");
    card.className = "albCard";
    const cover = a.cover_id ? `<img class="cover" src="/api/thumb/${a.cover_id}">` : `<div class="cover"></div>`;
    card.innerHTML = `${cover}<div class="meta"><div class="name">${esc(a.name)}</div><div class="cnt">${a.count} item${a.count === 1 ? "" : "s"}</div></div>`;
    card.addEventListener("click", () => { location.hash = "#/album/" + a.id; });
    grid.appendChild(card);
  }
}

async function openAlbum(id) {
  const gen = ++albumsGen;
  // Mark the album open before the fetch so a concurrent refresh (pollScan at
  // boot) doesn't swap in the album list on a cold #/album/<id> link.
  state.album = { id };
  const album = await api(`/api/albums/${id}`);
  if (gen !== albumsGen) return;
  state.album = album;
  const el = views.albums;
  el.innerHTML = `
    <div class="albHeader">
      <span class="back">&larr; Albums</span>
      <h2>${esc(album.name)}</h2>
      <span class="cnt" style="color:var(--muted)">${album.count} item${album.count === 1 ? "" : "s"}</span>
      <button class="btn danger" id="delAlbum">Delete album</button>
    </div>
    <div id="albumItems"></div>`;
  el.querySelector(".back").onclick = () => { location.hash = "#/albums"; };
  el.querySelector("#delAlbum").onclick = async () => {
    try {
      const res = await fetch(`/api/albums/${album.id}`, { method: "DELETE" });
      if (!res.ok) throw new Error("delete failed");
      location.hash = "#/albums";
    } catch {
      toast("Couldn't delete album");
    }
  };
  const container = el.querySelector("#albumItems");
  const items = await api(`/api/media?album=${album.id}&limit=1000`);
  if (gen !== albumsGen) return;
  albumItems = items;
  if (!items.length) {
    container.innerHTML = `<div class="empty" style="margin-top:6vh">Empty. Open a photo and use “Add to album”.</div>`;
    return;
  }
  const group = { key: null, grid: null };
  appendGrouped(container, items, group, {
    list: items,
    onRemove: async (it, cellEl) => {
      try {
        const res = await fetch(`/api/albums/${album.id}/items/${it.id}`, { method: "DELETE" });
        if (!res.ok) throw new Error("remove failed");
        cellEl.remove();
      } catch {
        toast("Couldn't remove from album");
      }
    },
  });
}

// ---- lightbox ----
const lb = $("#lightbox"), lbBody = $("#lbBody");
let currentItem = null, lbList = [], lbIndex = -1;
$("#lbClose").addEventListener("click", closeLightbox);
$("#lbPrev").addEventListener("click", (e) => { e.stopPropagation(); lbNav(-1); });
$("#lbNext").addEventListener("click", (e) => { e.stopPropagation(); lbNav(1); });
lb.addEventListener("click", (e) => { if (e.target === lb) closeLightbox(); });
document.addEventListener("keydown", (e) => {
  if (!lb.classList.contains("open")) return;
  // The geo picker owns the keyboard while open (Leaflet pans on arrows via
  // its own document listener, so these keys must still reach the document).
  if (document.querySelector(".geopicker")) return;
  // Don't hijack typing — let arrows move the caret and Escape stay in the field.
  const t = e.target;
  if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable)) return;
  if (e.key === "Escape") closeLightbox();
  else if (e.key === "ArrowLeft") lbNav(-1);
  else if (e.key === "ArrowRight") lbNav(1);
});

// Resolve a #/photo/<id> link to an item, preferring the current view's list so
// prev/next works; falls back to fetching a single item for a cold share link.
async function openItemById(id) {
  const list = currentBase === "albums" && albumItems.length ? albumItems : timelineItems;
  let it = list.find((x) => String(x.id) === String(id));
  if (it) return openLightbox(it, list);
  it = await api(`/api/media/${id}`);
  if (it && it.id) openLightbox(it, [it]);
}

function lbNav(delta) {
  if (lbIndex < 0) return;
  const ni = lbIndex + delta;
  if (ni >= 0 && ni < lbList.length) openLightbox(lbList[ni], lbList);
}

function openLightbox(it, list) {
  if (list) lbList = list;
  lbIndex = lbList.findIndex((x) => x.id === it.id);
  if (lbIndex < 0) { lbList = [it]; lbIndex = 0; }
  currentItem = it;

  const target = `#/photo/${it.id}`;        // shareable, linkable URL
  if (location.hash !== target) location.hash = target;

  lbBody.innerHTML = "";
  lb.classList.add("open");
  $("#lbPrev").classList.toggle("hidden", lbIndex <= 0);
  $("#lbNext").classList.toggle("hidden", lbIndex >= lbList.length - 1);

  if (it.kind === "photo") {
    const img = document.createElement("img");
    img.src = `/api/file/${it.id}`;
    lbBody.appendChild(img);
  } else {
    playWithFallback(it, [`/api/file/${it.id}`, `/api/file/${it.id}?proxy=1`]);
  }
  const actions = document.createElement("div");
  actions.className = "lbActions";
  actions.innerHTML = `<button class="btn" id="infoBtn">ⓘ Info</button><button class="btn" id="addAlbumBtn">+ Add to album</button>`;
  actions.querySelector("#infoBtn").addEventListener("click", (e) => { e.stopPropagation(); toggleInfo(); });
  actions.querySelector("#addAlbumBtn").addEventListener("click", (e) => { e.stopPropagation(); toggleAddPanel(); });
  lbBody.appendChild(actions);

  if (infoOpen) showInfo();   // keep the info panel open across items
  updateInfoBtn();
}

function fmtSize(b) {
  if (!b) return "";
  const u = ["B", "KB", "MB", "GB"];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return `${b.toFixed(i ? 1 : 0)} ${u[i]}`;
}
function fmtDateTime(ts) {
  return new Date(ts).toLocaleString(undefined, {
    weekday: "short", year: "numeric", month: "short", day: "numeric",
    hour: "2-digit", minute: "2-digit", timeZone: "UTC",
  });
}

let infoOpen = false; // persists across items so navigating keeps the panel open

function toggleInfo() {
  infoOpen = !infoOpen;
  if (infoOpen) showInfo(); else hideInfo();
  updateInfoBtn();
}

async function showInfo() {
  if (!currentItem || lbBody.querySelector(".infopanel")) return;
  const wantId = currentItem.id;
  const m = await api(`/api/media/${wantId}/meta`);
  // Guard against a fast navigation that changed the item mid-fetch.
  if (!infoOpen || !currentItem || currentItem.id !== m.id) return;
  const panel = document.createElement("div");
  panel.className = "infopanel";
  panel.addEventListener("click", (e) => e.stopPropagation());
  panel.innerHTML = renderInfo(m);
  lbBody.appendChild(panel);
  const eg = panel.querySelector(".editgeo");
  if (eg) eg.onclick = (e) => { e.preventDefault(); openGeoPicker(m); };
  const cg = panel.querySelector(".cleargeo");
  if (cg) cg.onclick = async (e) => {
    e.preventDefault();
    try {
      const res = await fetch(`/api/media/${m.id}/location`, { method: "DELETE" });
      if (!res.ok) throw new Error("clear failed");
      afterGeoChange(m.id);
    } catch {
      // Report a failed request (incl. a rejected fetch) instead of failing silently.
      toast("Couldn't clear location");
    }
  };
  wireTags(panel, m);
}

function wireTags(panel, m) {
  const chips = panel.querySelector("#tagchips");
  const input = panel.querySelector("#tagInput");
  // autocomplete from existing tags
  api("/api/tags").then((tags) => {
    const dl = panel.querySelector("#taglist");
    if (dl) dl.innerHTML = tags.map((t) => `<option value="${esc(t.name)}">`).join("");
  });
  const render = (tags) => {
    chips.innerHTML = (tags || []).map(tagChip).join("");
    chips.querySelectorAll(".tagchip").forEach(bindChip);
  };
  // Serialize mutations and their rendering: a fast second edit must never let
  // a delayed earlier response overwrite the newer chips.
  let chain = Promise.resolve();
  function bindChip(chip) {
    chip.querySelector(".t").onclick = () => filterByTag(chip.dataset.tag);
    chip.querySelector(".x").onclick = (e) => {
      e.stopPropagation();
      const name = chip.dataset.tag;
      chain = chain.then(async () => {
        try {
          const res = await fetch(`/api/media/${m.id}/tags?name=${encodeURIComponent(name)}`, { method: "DELETE" });
          if (!res.ok) throw new Error("remove failed");
          // Look the chip up by name: an add that finished while this was
          // queued re-renders the chips, leaving `chip` detached.
          chips.querySelectorAll(".tagchip").forEach((c) => { if (c.dataset.tag === name) c.remove(); });
        } catch {
          // Swallow so a failed request (incl. a rejected fetch) doesn't leave
          // the queue rejected and silently drop later edits.
          toast("Couldn't remove tag");
        }
      });
    };
  }
  chips.querySelectorAll(".tagchip").forEach(bindChip);
  input.addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    const name = input.value.trim();
    if (!name) return;
    input.value = "";
    chain = chain.then(async () => {
      try {
        const res = await fetch(`/api/media/${m.id}/tags`, {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ tags: [name] }),
        });
        if (!res.ok) throw new Error("add failed");
        const data = await res.json();
        render(data.tags);
      } catch {
        // Swallow so a failed request (incl. a rejected fetch) doesn't leave
        // the queue rejected and silently drop later edits.
        toast("Couldn't add tag");
        if (input.value === "") input.value = name; // restore only if the user hasn't typed more
      }
    });
  });
}

function hideInfo() {
  const p = lbBody.querySelector(".infopanel");
  if (p) p.remove();
}

function updateInfoBtn() {
  const b = lbBody.querySelector("#infoBtn");
  if (b) b.classList.toggle("active", infoOpen);
}

function renderInfo(m) {
  const row = (k, v) => v ? `<div class="irow"><span class="k">${k}</span><span class="v">${esc(String(v))}</span></div>` : "";
  const mp = m.width && m.height ? ` (${(m.width * m.height / 1e6).toFixed(1)} MP)` : "";
  let html = `<div class="ihead">Details</div>`;
  html += row("File", m.filename);
  html += row("Taken", fmtDateTime(m.taken_at));
  html += row("Type", m.kind === "video" ? "Video" : "Photo");
  if (m.width) html += row("Dimensions", `${m.width} × ${m.height}${mp}`);
  if (m.kind === "video" && m.duration) html += row("Duration", fmtDur(m.duration));
  if (m.codec) html += row("Codec", m.codec);
  html += row("Size", fmtSize(m.size));

  const cam = [m.camera_make, m.camera_model].filter(Boolean).join(" ");
  if (cam || (m.details && m.details.length)) {
    html += `<div class="ihead">Camera</div>`;
    html += row("Camera", cam);
    for (const d of (m.details || [])) html += row(d.label, d.value);
  }

  html += `<div class="ihead">Location</div>`;
  if (m.lat != null) {
    if (m.place) html += row("Place", m.place);
    html += row("Coordinates", `${m.lat.toFixed(5)}, ${m.lon.toFixed(5)}`);
    html += row("Source", m.geo_source === "manual" ? "Set manually" : "From file");
    html += `<div class="irow"><span class="k"></span><span class="v"><a href="https://www.openstreetmap.org/?mlat=${m.lat}&mlon=${m.lon}#map=15/${m.lat}/${m.lon}" target="_blank" rel="noreferrer">Open in OpenStreetMap ↗</a></span></div>`;
    html += `<div class="irow"><span class="k"></span><span class="v"><a href="#" class="editgeo">Edit location</a>` +
      (m.geo_source === "manual" ? ` · <a href="#" class="cleargeo">Clear</a>` : ``) + `</span></div>`;
  } else {
    html += `<div class="irow"><span class="v"><a href="#" class="editgeo">+ Set location</a></span></div>`;
  }

  html += `<div class="ihead">Tags</div>`;
  html += `<div class="tagchips" id="tagchips">${(m.tags || []).map(tagChip).join("")}</div>`;
  html += `<input id="tagInput" class="taginput" placeholder="Add a tag…" list="taglist" autocomplete="off">`;
  html += `<datalist id="taglist"></datalist>`;
  return html;
}

function tagChip(name) {
  const n = esc(name);
  return `<span class="tagchip" data-tag="${n}">` +
    `<button type="button" class="t" aria-label="Filter by tag ${n}">${n}</button>` +
    `<button type="button" class="x" aria-label="Remove tag ${n}">×</button></span>`;
}

// After a location is set/cleared, refresh the panel, the open item, and the map.
async function afterGeoChange(id) {
  const fresh = await api(`/api/media/${id}`);
  // Re-check after the await: the viewer may have closed or moved to another item.
  if (currentItem && currentItem.id === id && fresh && fresh.id === id) {
    currentItem.lat = fresh.lat; currentItem.lon = fresh.lon; currentItem.geo_source = fresh.geo_source;
  }
  hideInfo();
  if (infoOpen) showInfo();
  if (mapInited) initMap();
  // Refresh the timeline so location badges and the "Located only" filter
  // reflect the change (a set item gains a badge; a cleared one may drop out).
  resetTimeline();
}

// Map-pick editor for manual geotags. Each picker owns its own Leaflet map
// (stored on the overlay) so a stale save from a dismissed picker can't tear
// down a newer one.
function openGeoPicker(m) {
  // Clicking/panning a repeated copy of the world yields lng outside [-180,180].
  const wrapLon = (lng) => ((lng + 180) % 360 + 360) % 360 - 180;
  const lat = m.lat != null ? m.lat : 20, lon = m.lon != null ? m.lon : 0, z = m.lat != null ? 12 : 2;
  const ov = document.createElement("div");
  ov.className = "geopicker";
  ov.innerHTML =
    `<div class="gp-box" role="dialog" aria-modal="true" aria-label="Set location" onclick="event.stopPropagation()">
       <div class="gp-head">Click the map — or focus it and pan with the arrow keys — to set this item's location.</div>
       <div class="gp-map" id="gpMap" tabindex="0"></div>
       <div class="gp-foot"><span class="gp-coord" id="gpCoord">${m.lat != null ? m.lat.toFixed(5) + ", " + m.lon.toFixed(5) : "No location picked"}</span>
         <span class="gp-actions"><button class="btn" id="gpCancel">Cancel</button><button class="btn" id="gpCenter">Use map centre</button><button class="btn active" id="gpSave" disabled>Save</button></span></div>
     </div>`;
  ov.addEventListener("click", () => closeGeoPicker(ov));
  document.body.appendChild(ov);

  // Escape closes just the picker, not the viewer behind it. Arrows are left
  // to bubble: Leaflet's keyboard panning listens on the document, and the
  // lightbox key handler ignores them while a picker is open.
  ov._onKey = (e) => {
    if (e.key === "Escape") { e.stopPropagation(); closeGeoPicker(ov); }
  };
  ov.addEventListener("keydown", ov._onKey);

  const map = L.map("gpMap").setView([lat, lon], z);
  ov._map = map;
  L.tileLayer("https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png", { maxZoom: 19, attribution: "&copy; OpenStreetMap" }).addTo(map);
  let marker = m.lat != null ? L.marker([lat, lon]).addTo(map) : null;
  let picked = m.lat != null ? { lat, lon } : null;
  setTimeout(() => { if (ov.isConnected) map.invalidateSize(); }, 60);
  // Move focus into the picker so arrow-key panning works and keys stay captured.
  map.getContainer().focus();

  const pick = (plat, plng) => {
    picked = { lat: plat, lon: wrapLon(plng) };
    const ll = [picked.lat, picked.lon];
    if (marker) marker.setLatLng(ll); else marker = L.marker(ll).addTo(map);
    ov.querySelector("#gpCoord").textContent = picked.lat.toFixed(5) + ", " + picked.lon.toFixed(5);
    ov.querySelector("#gpSave").disabled = false;
  };

  map.on("click", (e) => pick(e.latlng.lat, e.latlng.lng));
  ov.querySelector("#gpCenter").onclick = (e) => {
    e.stopPropagation();
    const c = map.getCenter();
    pick(c.lat, c.lng);
  };
  ov.querySelector("#gpCancel").onclick = (e) => { e.stopPropagation(); closeGeoPicker(ov); };
  ov.querySelector("#gpSave").onclick = async (e) => {
    e.stopPropagation();
    if (!picked) return;
    const saveBtn = ov.querySelector("#gpSave");
    saveBtn.disabled = true; // guard against a double submit
    let res;
    try {
      res = await fetch(`/api/media/${m.id}/location`, {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ lat: picked.lat, lon: picked.lon }),
      });
    } catch {
      res = null; // a dropped request shouldn't leave Save stuck disabled
    }
    if (!res || !res.ok) { // keep the picker open so the pick isn't lost
      ov.querySelector("#gpCoord").textContent = "Save failed — try again";
      saveBtn.disabled = false;
      return;
    }
    // The save succeeded server-side, so always refresh; only close this
    // overlay if it's still the one on screen.
    if (ov.isConnected) closeGeoPicker(ov);
    afterGeoChange(m.id);
  };
}
function closeGeoPicker(ov) {
  if (ov && ov._onKey) ov.removeEventListener("keydown", ov._onKey);
  if (ov && ov._map) { ov._map.remove(); ov._map = null; }
  ov.remove();
}
function closeLightbox() {
  // Navigate back to the base view so the URL stays correct and shareable.
  if (location.hash.startsWith("#/photo/")) location.hash = baseHash || "#/";
  else closeLightboxUI();
}
function closeLightboxUI() { lb.classList.remove("open"); lbBody.innerHTML = ""; currentItem = null; }

function playWithFallback(it, sources) {
  let i = 0;
  const v = document.createElement("video");
  v.controls = true; v.autoplay = true; v.playsInline = true;
  lbBody.appendChild(v);
  const next = () => {
    if (++i < sources.length) { v.src = sources[i]; v.load(); }
    else {
      const a = lbBody.querySelector(".lbActions");
      lbBody.innerHTML = `<div class="notice">This video can’t play in the browser` +
        (it.codec ? ` (${it.codec})` : ``) + `.<br><a href="/api/file/${it.id}" download>Download original</a></div>`;
      if (a) lbBody.appendChild(a);
    }
  };
  v.addEventListener("error", next);
  v.addEventListener("loadedmetadata", () => { if (v.videoWidth === 0) next(); });
  v.src = sources[i];
}

async function toggleAddPanel() {
  const existing = lbBody.querySelector(".addpanel");
  if (existing) { existing.remove(); return; }
  const albums = await api("/api/albums");
  const panel = document.createElement("div");
  panel.className = "addpanel";
  panel.addEventListener("click", (e) => e.stopPropagation());
  let rows = albums.map((a) => `<div class="row" data-id="${a.id}">${esc(a.name)} <span style="color:var(--muted)">(${a.count})</span></div>`).join("");
  panel.innerHTML =
    `<div style="color:var(--muted);font-size:12px;padding:0 9px 6px">Add to…</div>${rows}` +
    `<div class="row" style="border-top:1px solid var(--line);margin-top:4px">` +
    `<input id="addNewAlbum" placeholder="New album…" style="width:100%;background:var(--bg);color:var(--fg);border:1px solid var(--line);border-radius:6px;padding:5px 8px"></div>`;
  panel.querySelectorAll(".row[data-id]").forEach((row) =>
    row.addEventListener("click", () => addToAlbum(Number(row.dataset.id))));
  const inp = panel.querySelector("#addNewAlbum");
  inp.addEventListener("keydown", async (e) => {
    if (e.key !== "Enter" || !inp.value.trim()) return;
    const res = await fetch("/api/albums", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: inp.value.trim() }) }).then((r) => r.json());
    addToAlbum(res.id);
  });
  lbBody.appendChild(panel);
}

async function addToAlbum(albumId) {
  if (!currentItem) return;
  await fetch(`/api/albums/${albumId}/items`, {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ media_ids: [currentItem.id] }),
  });
  const panel = lbBody.querySelector(".addpanel");
  if (panel) panel.innerHTML = `<div class="row" style="color:var(--accent)">Added ✓</div>`;
  setTimeout(() => { const p = lbBody.querySelector(".addpanel"); if (p) p.remove(); }, 900);
}

// ---- map ----
let map, markers;
async function initMap() {
  if (!mapInited) {
    mapInited = true;
    map = L.map("map").setView([20, 0], 2);
    L.tileLayer("https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png", { maxZoom: 19, attribution: "&copy; OpenStreetMap" }).addTo(map);
    markers = L.markerClusterGroup({ chunkedLoading: true }).addTo(map);
  }
  setTimeout(() => map.invalidateSize(), 50);
  const pts = await api("/api/map");
  markers.clearLayers();
  const bounds = [];
  for (const p of pts) {
    const m = L.marker([p.lat, p.lon]).addTo(markers);
    m.on("click", async () => openLightbox(await api(`/api/media/${p.id}`)));
    bounds.push([p.lat, p.lon]);
  }
  if (bounds.length) map.fitBounds(bounds, { padding: [40, 40], maxZoom: 14 });
}

// ---- scan ----
const scanBtn = $("#scanBtn"), statusEl = $("#status");
scanBtn.addEventListener("click", async () => { await fetch("/api/scan", { method: "POST" }); pollScan(); });
async function pollScan() {
  const st = await api("/api/scan/status");
  if (st.running) {
    scanBtn.disabled = true;
    statusEl.textContent = `Scanning… ${st.seen} seen, ${st.added} added, ${st.skipped} skipped`;
    setTimeout(pollScan, 1000);
  } else {
    scanBtn.disabled = false;
    if (st.seen) statusEl.textContent = `Indexed ${st.added} new, ${st.updated} updated` + (st.removed ? `, ${st.removed} removed` : "");
    resetTimeline();
    if (mapInited) initMap();
    if (!views.albums.classList.contains("hidden") && !state.album) renderAlbumList();
  }
}

// ---- boot ----
window.addEventListener("hashchange", route);
resetTimeline();
route();        // apply the initial URL (deep link / shared link)
pollScan();
