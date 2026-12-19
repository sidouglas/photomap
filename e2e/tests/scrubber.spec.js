// Timeline date scrubber: month histogram, rail visibility, and jumping.
// The test library spans two months: tokyo (Jul 2024), paris + london (Jun 2024).
const { test, expect, failNext } = require("../fixtures");

test("months endpoint follows the timeline filters", async ({ request }) => {
  expect(await (await request.get("/api/media/months")).json()).toEqual([
    { month: "2024-07", count: 1 },
    { month: "2024-06", count: 2 },
  ]);
  // Only paris + london carry GPS.
  expect(await (await request.get("/api/media/months?geo=1")).json()).toEqual([{ month: "2024-06", count: 2 }]);
});

test("scrubber shows on the timeline, names months, and jumps by keyboard", async ({ page }) => {
  await page.goto("/");
  const rail = page.locator("#scrubber");
  await expect(rail).toBeVisible();
  await expect(rail.locator(".sc-year")).toHaveText(["2024", "Jun"]);
  await expect(rail).toHaveAttribute("aria-valuetext", "July 2024");

  await rail.focus();
  await page.keyboard.press("End");
  await expect(rail.locator(".sc-bubble")).toHaveText("June 2024");

  // A filter leaving a single month hides the rail; other views never show it.
  await page.locator("#geoFilter").check();
  await expect(rail).toBeHidden();
  await page.locator("#geoFilter").uncheck();
  await expect(rail).toBeVisible();
  await page.locator('.tab[data-view="albums"]').click();
  await expect(rail).toBeHidden();
});

test("a filter change hides the rail until the matching histogram arrives", async ({ page }) => {
  await page.goto("/");
  const rail = page.locator("#scrubber");
  await expect(rail).toBeVisible();

  // Hold the next months request: the old histogram's offsets don't apply to
  // the new filter, so the rail must not stay usable in the meantime.
  let release;
  const held = new Promise((r) => (release = r));
  await page.route(/\/api\/media\/months/, async (route) => { await held; await route.continue(); });
  await page.locator("#kindFilter").selectOption("photo");
  await expect(rail).toBeHidden();
  release();
  await expect(rail).toBeVisible();
  await expect(rail).toHaveAttribute("aria-valuetext", "July 2024");
});

test("a failed page above a jump can be retried", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator(".cell")).toHaveCount(3);

  // Start the window one item in (as a jump would), with the page above failing.
  const lift = await failNext(page, "GET", /\/api\/media\?.*offset=0/, "500");
  await page.evaluate(() => startWindow(1));
  await expect(page.locator(".cell")).toHaveCount(2);
  await expect.poll(() => page.evaluate(() => tl.loadingUp)).toBe(false);
  expect(await page.evaluate(() => tl.start)).toBe(1);

  // The next attempt succeeds and fills in the missing item.
  await lift();
  await page.evaluate(() => loadUp());
  await expect(page.locator(".cell")).toHaveCount(3);
  expect(await page.evaluate(() => tl.start)).toBe(0);
});
