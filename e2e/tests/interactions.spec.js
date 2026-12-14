// Core viewer interactions that are async or keyboard-driven, and so beyond
// the reach of the Go unit tests.
const { test, expect, openWithInfo } = require("../fixtures");

const lonOf = (text) => Number(text.split(",")[1]);

test("geotag changes refresh the timeline and Located-only membership", async ({ page, ids }) => {
  await page.goto("/");
  await page.locator("#geoFilter").check();
  const cells = page.locator(".cell");
  const tokyo = page.locator(`.cell:has(img[src="/api/thumb/${ids.tokyo}"])`);
  await expect(cells).toHaveCount(2); // london + paris carry GPS; tokyo doesn't
  await expect(tokyo).toHaveCount(0);

  // Set a location on tokyo: it joins the located-only timeline with a badge.
  await page.goto(`/#/photo/${ids.tokyo}`);
  await page.locator("#infoBtn").click();
  await page.locator(".editgeo").click();
  await page.locator("#gpCenter").click();
  await page.locator("#gpSave").click();
  await expect(page.locator(".geopicker")).toHaveCount(0);
  await expect(page.locator(".infopanel")).toContainText("Set manually");
  await page.keyboard.press("Escape");
  await expect(cells).toHaveCount(3);
  await expect(tokyo.locator(".badge.geo")).toBeVisible();

  // Clear it again: tokyo drops back out.
  await tokyo.click();
  await page.locator(".cleargeo").click();
  await expect(page.locator(".infopanel .editgeo")).toHaveText("+ Set location");
  await page.keyboard.press("Escape");
  await expect(cells).toHaveCount(2);
  await expect(tokyo).toHaveCount(0);
});

test("geo picker is keyboard-operable and keeps nav keys away from the viewer", async ({ page, ids }) => {
  // paris sits between tokyo and london, so a leaked arrow key would navigate.
  await openWithInfo(page, ids.paris);
  const photoURL = new RegExp(`#/photo/${ids.paris}$`);
  await page.locator(".editgeo").click();

  const mapEl = page.locator("#gpMap");
  await expect(mapEl).toBeFocused();
  const coord = page.locator("#gpCoord");
  const startLon = lonOf(await coord.textContent());

  for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowLeft");
  await expect(page).toHaveURL(photoURL);
  await expect(page.locator(".geopicker")).toBeVisible();

  // "Use map centre" via the keyboard picks the panned-to (further east) spot.
  const center = page.locator("#gpCenter");
  await expect.poll(async () => {
    await center.focus();
    await page.keyboard.press("Enter");
    return lonOf(await coord.textContent());
  }).toBeGreaterThan(startLon);
  await expect(page.locator("#gpSave")).toBeEnabled();

  // Escape closes only the picker; the viewer stays on the same item.
  await page.keyboard.press("Escape");
  await expect(page.locator(".geopicker")).toHaveCount(0);
  await expect(page.locator("#lightbox")).toHaveClass(/open/);
  await expect(page).toHaveURL(photoURL);

  // With the picker gone, the keys reach the viewer again.
  await page.keyboard.press("ArrowRight");
  await expect(page).toHaveURL(new RegExp(`#/photo/${ids.london}$`));
});

// Hold back the response to the first `method` request on `url` until
// release() is called; the request itself reaches the server immediately.
async function holdFirstResponse(page, method, url) {
  let release, held = false;
  const gate = new Promise((r) => (release = r));
  let delivered;
  const done = new Promise((r) => (delivered = r));
  await page.route(url, async (route) => {
    if (route.request().method() !== method || held) return route.fallback();
    held = true;
    const res = await route.fetch();
    await gate;
    await route.fulfill({ response: res });
    delivered();
  });
  return { release, done };
}

test("a delayed tag add can't overwrite a newer add", async ({ page, ids }) => {
  await openWithInfo(page, ids.london);
  const hold = await holdFirstResponse(page, "POST", `**/api/media/${ids.london}/tags`);
  const input = page.locator("#tagInput");
  await input.fill("alpha");
  await input.press("Enter");
  await input.fill("beta");
  await input.press("Enter");

  hold.release();
  await hold.done;
  await expect(page.locator(".tagchip")).toHaveCount(2);
  await expect(page.locator(".tagchip .t")).toHaveText(["alpha", "beta"]);
});

test("removing a tag while an add is in flight sticks", async ({ page, ids, request }) => {
  await request.post(`/api/media/${ids.london}/tags`, { data: { tags: ["seed"] } });
  await openWithInfo(page, ids.london);
  const hold = await holdFirstResponse(page, "POST", `**/api/media/${ids.london}/tags`);
  const input = page.locator("#tagInput");
  await input.fill("alpha");
  await input.press("Enter");
  await page.locator('.tagchip[data-tag="seed"] .x').click();

  hold.release();
  await hold.done;
  await expect(page.locator(".tagchip .t")).toHaveText(["alpha"]);
  const meta = await (await request.get(`/api/media/${ids.london}/meta`)).json();
  expect(meta.tags).toEqual(["alpha"]);
});
