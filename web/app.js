"use strict";

const $ = (s) => document.querySelector(s);
const api = (p) => fetch(p).then((r) => r.json());

// ---- view switching ----
const views = { timeline: $("#timeline"), map: $("#map") };
let mapInited = false;

document.querySelectorAll(".tab").forEach((t) => {
  t.addEventListener("click", () => {
    document.querySelectorAll(".tab").forEach((x) => x.classList.remove("active"));
    t.classList.add("active");
    const v = t.dataset.view;
    views.timeline.classList.toggle("hidden", v !== "timeline");
    views.map.classList.toggle("hidden", v !== "map");
    if (v === "map") initMap();
  });
});

// ---- timeline (paginated / infinite scroll) ----
const PAGE = 200;
const tl = { offset: 0, loading: false, done: false, dayKey: null, grid: null };

function dayLabel(ts) {
  // ts is an RFC3339 string from the API (time.Time JSON), not unix seconds.
  return new Date(ts).toLocaleDateString(undefined, {
    weekday: "long", year: "numeric", month: "long", day: "numeric",
  });
}

function resetTimeline() {
  Object.assign(tl, { offset: 0, loading: false, done: false, dayKey: null, grid: null });
  views.timeline.innerHTML = `<div id="sentinel"></div>`;
  observeSentinel();
  loadMore();
}

async function loadMore() {
  if (tl.loading || tl.done) return;
  tl.loading = true;
  const items = await api(`/api/media?limit=${PAGE}&offset=${tl.offset}`);
  if (items.length < PAGE) tl.done = true;
  tl.offset += items.length;

  if (!items.length && tl.offset === 0) {
    views.timeline.innerHTML =
      `<div class="empty">No media indexed yet.<br>Click <b>Scan</b> to index your library.</div>`;
    return;
  }
  const sentinel = $("#sentinel");
  for (const it of items) {
    const k = dayLabel(it.taken_at);
    if (k !== tl.dayKey) {
      tl.dayKey = k;
      const group = document.createElement("div");
      group.className = "daygroup";
      group.innerHTML = `<h2>${k}</h2>`;
      tl.grid = document.createElement("div");
      tl.grid.className = "grid";
      group.appendChild(tl.grid);
      views.timeline.insertBefore(group, sentinel);
    }
    tl.grid.appendChild(cell(it));
  }
  tl.loading = false;
}

let io;
function observeSentinel() {
  if (io) io.disconnect();
  io = new IntersectionObserver((entries) => {
    if (entries[0].isIntersecting) loadMore();
  }, { rootMargin: "600px" });
  const s = $("#sentinel");
  if (s) io.observe(s);
}

function fmtDur(sec) {
  sec = Math.round(sec || 0);
  const m = Math.floor(sec / 60), s = sec % 60;
  return `${m}:${String(s).padStart(2, "0")}`;
}

function cell(it) {
  const c = document.createElement("div");
  c.className = "cell";
  const img = document.createElement("img");
  img.loading = "lazy";
  img.src = `/api/thumb/${it.id}`;
  // Fallback glyph when no thumbnail: play triangle for video, mountains for photo.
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
  c.addEventListener("click", () => openLightbox(it));
  return c;
}

// ---- lightbox ----
const lb = $("#lightbox"), lbBody = $("#lbBody");
$("#lbClose").addEventListener("click", closeLightbox);
lb.addEventListener("click", (e) => { if (e.target === lb) closeLightbox(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeLightbox(); });

function openLightbox(it) {
  lbBody.innerHTML = "";
  lb.classList.add("open");
  if (it.kind === "photo") {
    const img = document.createElement("img");
    img.src = `/api/file/${it.id}`;
    lbBody.appendChild(img);
    return;
  }
  // Video: try the original first (Safari/newer Chrome decode HEVC natively),
  // then the .LRV proxy, then offer a download. A codec the browser can't
  // decode may fire `error` OR silently load with videoWidth===0, so check both.
  playWithFallback(it, [
    `/api/file/${it.id}`,
    `/api/file/${it.id}?proxy=1`,
  ]);
}

function playWithFallback(it, sources) {
  let i = 0;
  const v = document.createElement("video");
  v.controls = true;
  v.autoplay = true;
  v.playsInline = true;
  lbBody.appendChild(v);

  const next = () => {
    i++;
    if (i < sources.length) {
      v.src = sources[i];
      v.load();
    } else {
      lbBody.innerHTML =
        `<div class="notice">This video can’t play in the browser` +
        (it.codec ? ` (${it.codec})` : ``) + `.<br>` +
        `<a href="/api/file/${it.id}" download>Download original</a></div>`;
    }
  };
  v.addEventListener("error", next);
  v.addEventListener("loadedmetadata", () => {
    if (v.videoWidth === 0) next(); // audio loaded but video track undecodable
  });
  v.src = sources[i];
}
function closeLightbox() {
  lb.classList.remove("open");
  lbBody.innerHTML = "";
}

// ---- map ----
let map, markers;
async function initMap() {
  if (!mapInited) {
    mapInited = true;
    map = L.map("map").setView([20, 0], 2);
    L.tileLayer("https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png", {
      maxZoom: 19, attribution: "&copy; OpenStreetMap",
    }).addTo(map);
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
scanBtn.addEventListener("click", async () => {
  await fetch("/api/scan", { method: "POST" });
  pollScan();
});
async function pollScan() {
  const st = await api("/api/scan/status");
  if (st.running) {
    scanBtn.disabled = true;
    statusEl.textContent = `Scanning… ${st.seen} seen, ${st.added} added, ${st.skipped} skipped`;
    setTimeout(pollScan, 1000);
  } else {
    scanBtn.disabled = false;
    if (st.seen) statusEl.textContent = `Indexed ${st.added} new, ${st.updated} updated`;
    resetTimeline();
    if (mapInited) initMap();
  }
}

// ---- boot ----
resetTimeline();
pollScan();
