// Test fixtures: a private photomap server per test, plus viewer helpers.
const { test: base, expect } = require("@playwright/test");
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { bin } = require("./global-setup");

const LIBRARY = path.join(__dirname, "library");

// Boot the binary against a temp copy of ./library and a temp cache (never the
// real library or ./data), wait for it to report its ephemeral port, then scan.
async function startServer() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "photomap-e2e-"));
  const library = path.join(dir, "library");
  fs.cpSync(LIBRARY, library, { recursive: true });

  const proc = spawn(bin, ["-library", library, "-cache", path.join(dir, "cache"), "-addr", "127.0.0.1:0"], {
    stdio: ["ignore", "pipe", "pipe"],
  });
  let log = "";
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`photomap did not start:\n${log}`)), 15000);
    const onData = (buf) => {
      log += buf;
      const m = log.match(/listening on (\S+)/);
      if (m) { clearTimeout(timer); resolve(`http://${m[1]}`); }
    };
    proc.stdout.on("data", onData);
    proc.stderr.on("data", onData);
    proc.on("exit", (code) => { clearTimeout(timer); reject(new Error(`photomap exited (${code}):\n${log}`)); });
  });

  await fetch(`${url}/api/scan`, { method: "POST" });
  await expect.poll(async () => {
    const st = await (await fetch(`${url}/api/scan/status`)).json();
    return !st.running && st.seen > 0;
  }, { timeout: 15000 }).toBe(true);

  const items = await (await fetch(`${url}/api/media`)).json();
  const ids = Object.fromEntries(items.map((it) => [path.basename(it.path, path.extname(it.path)), it.id]));

  return {
    url,
    ids, // e.g. { tokyo: 1, paris: 2, london: 3 }
    async stop() {
      proc.removeAllListeners("exit");
      proc.kill();
      await new Promise((r) => (proc.exitCode !== null ? r() : proc.once("exit", r)));
      fs.rmSync(dir, { recursive: true, force: true });
    },
  };
}

const test = base.extend({
  server: async ({}, use) => {
    const s = await startServer();
    await use(s);
    await s.stop();
  },
  baseURL: async ({ server }, use) => use(server.url),
  ids: async ({ server }, use) => use(server.ids),

  page: async ({ page }, use) => {
    // Map tiles aren't needed to drive the UI; keep tests off the tile servers.
    await page.route(/tile\.openstreetmap\.org/, (r) => r.abort());
    // Any uncaught exception or unhandled rejection is a failure: that's how a
    // "silent" front-end failure shows up.
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await use(page);
    expect(errors, "uncaught page errors").toEqual([]);
  },
});

// Make the next `method` request matching `url` fail, either as a dropped
// connection ("abort": fetch rejects) or as an HTTP 500 ("500": !res.ok).
// Other requests pass through. Returns a function that lifts the failure.
async function failNext(page, method, url, mode, { times = 1 } = {}) {
  let left = times;
  const handler = (route) => {
    if (route.request().method() !== method || left <= 0) return route.fallback();
    left--;
    return mode === "abort" ? route.abort("failed") : route.fulfill({ status: 500, body: "injected failure" });
  };
  await page.route(url, handler);
  return () => page.unroute(url, handler);
}

// Open an item from the timeline (so prev/next works) and show its info panel.
async function openWithInfo(page, id) {
  await page.goto("/");
  await page.locator(`.cell img[src="/api/thumb/${id}"]`).click();
  await expect(page).toHaveURL(new RegExp(`#/photo/${id}$`));
  await page.locator("#infoBtn").click();
  await expect(page.locator(".infopanel")).toBeVisible();
}

const toast = (page) => page.locator("#toast.show");

module.exports = { test, expect, failNext, openWithInfo, toast };
