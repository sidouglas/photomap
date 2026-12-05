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

// ---- timeline ----
function dayKey(ts) {
  const d = new Date(ts * 1000);
  return d.toLocaleDateString(undefined, { weekday: "long", year: "numeric", month: "long", day: "numeric" });
}

async function loadTimeline() {
  const items = await api("/api/media?limit=1000");
  const main = views.timeline;
  main.innerHTML = "";
  if (!items.length) {
    main.innerHTML = `<div class="empty">No media indexed yet.<br>Click <b>Scan</b> to index your library.</div>`;
    return;
  }
  let curKey = null, grid = null;
  for (const it of items) {
    const k = dayKey(it.taken_at);
    if (k !== curKey) {
      curKey = k;
      const group = document.createElement("div");
      group.className = "daygroup";
      group.innerHTML = `<h2>${k}</h2>`;
      grid = document.createElement("div");
      grid.className = "grid";
      group.appendChild(grid);
      main.appendChild(group);
    }
    grid.appendChild(cell(it));
  }
}

function cell(it) {
  const c = document.createElement("div");
  c.className = "cell";
  if (it.kind === "photo") {
    const img = document.createElement("img");
    img.loading = "lazy";
    img.src = `/api/thumb/${it.id}`;
    c.appendChild(img);
  } else {
    c.innerHTML = `<div class="vid">&#9658;</div>`;
  }
  if (it.lat != null) {
    const b = document.createElement("div");
    b.className = "badge";
    b.textContent = "◉"; // geotag dot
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
  if (it.kind === "photo") {
    const img = document.createElement("img");
    img.src = `/api/file/${it.id}`;
    lbBody.appendChild(img);
  } else {
    const v = document.createElement("video");
    v.src = `/api/file/${it.id}`;
    v.controls = true;
    v.autoplay = true;
    lbBody.appendChild(v);
  }
  lb.classList.add("open");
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
    markers = L.layerGroup().addTo(map);
  }
  setTimeout(() => map.invalidateSize(), 50);
  const pts = await api("/api/map");
  markers.clearLayers();
  const bounds = [];
  for (const p of pts) {
    const m = L.marker([p.lat, p.lon]).addTo(markers);
    m.on("click", () => openLightbox({ id: p.id, kind: p.kind, lat: p.lat }));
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
    loadTimeline();
    if (mapInited) initMap();
  }
}

// ---- boot ----
loadTimeline();
pollScan(); // reflect a scan already in progress
