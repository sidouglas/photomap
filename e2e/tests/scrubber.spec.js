// Timeline date scrubber: month histogram, rail visibility, and jumping.
// The test library spans two months: tokyo (Jul 2024), paris + london (Jun 2024).
const { test, expect } = require("../fixtures");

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
