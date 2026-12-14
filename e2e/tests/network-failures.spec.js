// Every mutation must survive a failed request — both a dropped connection
// (fetch rejects) and an HTTP error (!res.ok) — by telling the user, leaving
// the UI usable, and working normally once the network recovers.
const { test, expect, failNext, openWithInfo, toast } = require("../fixtures");

const MODES = ["abort", "500"];

for (const mode of MODES) {
  test.describe(`failed request (${mode})`, () => {
    test("map-pick save keeps the picker open with Save re-enabled", async ({ page, ids }) => {
      await openWithInfo(page, ids.tokyo);
      await page.locator(".editgeo").click();
      await page.locator("#gpCenter").click();
      const save = page.locator("#gpSave");
      await expect(save).toBeEnabled();

      const lift = await failNext(page, "PUT", `**/api/media/${ids.tokyo}/location`, mode);
      await save.click();
      await expect(page.locator("#gpCoord")).toHaveText("Save failed — try again");
      await expect(save).toBeEnabled();
      await expect(page.locator(".geopicker")).toBeVisible();

      await lift();
      await save.click();
      await expect(page.locator(".geopicker")).toHaveCount(0);
      await expect(page.locator(".infopanel")).toContainText("Set manually");
    });

    test("clear location reports the failure and can be retried", async ({ page, ids, request }) => {
      await request.put(`/api/media/${ids.tokyo}/location`, { data: { lat: 35.68, lon: 139.69 } });
      await openWithInfo(page, ids.tokyo);

      const lift = await failNext(page, "DELETE", `**/api/media/${ids.tokyo}/location`, mode);
      await page.locator(".cleargeo").click();
      await expect(toast(page)).toHaveText("Couldn't clear location");
      await expect(page.locator(".infopanel")).toContainText("Set manually");

      await lift();
      await page.locator(".cleargeo").click();
      await expect(page.locator(".infopanel .editgeo")).toHaveText("+ Set location");
    });

    test("add tag reports the failure, restores the input, and the queue recovers", async ({ page, ids, request }) => {
      await openWithInfo(page, ids.london);
      const input = page.locator("#tagInput");

      const lift = await failNext(page, "POST", `**/api/media/${ids.london}/tags`, mode);
      await input.fill("beach");
      await input.press("Enter");
      await expect(toast(page)).toHaveText("Couldn't add tag");
      await expect(input).toHaveValue("beach");
      await expect(page.locator(".tagchip")).toHaveCount(0);

      // A later edit still goes through: the failure didn't poison the queue.
      await lift();
      await input.press("Enter");
      await expect(page.locator(".tagchip")).toHaveAttribute("data-tag", "beach");
      const meta = await (await request.get(`/api/media/${ids.london}/meta`)).json();
      expect(meta.tags).toEqual(["beach"]);
    });

    test("remove tag reports the failure, keeps the chip, and the queue recovers", async ({ page, ids, request }) => {
      await request.post(`/api/media/${ids.london}/tags`, { data: { tags: ["beach"] } });
      await openWithInfo(page, ids.london);
      const chip = page.locator('.tagchip[data-tag="beach"]');

      const lift = await failNext(page, "DELETE", new RegExp(`/api/media/${ids.london}/tags\\?name=`), mode);
      await chip.locator(".x").click();
      await expect(toast(page)).toHaveText("Couldn't remove tag");
      await expect(chip).toBeVisible();

      await lift();
      await chip.locator(".x").click();
      await expect(chip).toHaveCount(0);
      const meta = await (await request.get(`/api/media/${ids.london}/meta`)).json();
      expect(meta.tags).toEqual([]);
    });

    test("album delete and item removal report failures and can be retried", async ({ page, ids, request }) => {
      const { id: album } = await (await request.post("/api/albums", { data: { name: "Trip" } })).json();
      await request.post(`/api/albums/${album}/items`, { data: { media_ids: [ids.paris] } });
      await page.goto(`/#/album/${album}`);
      const cell = page.locator(`#albums .cell:has(img[src="/api/thumb/${ids.paris}"])`);
      await expect(cell).toBeVisible();

      let lift = await failNext(page, "DELETE", `**/api/albums/${album}/items/${ids.paris}`, mode);
      await cell.locator(".badge.rm").click();
      await expect(toast(page)).toHaveText("Couldn't remove from album");
      await expect(cell).toBeVisible();
      await lift();
      await cell.locator(".badge.rm").click();
      await expect(cell).toHaveCount(0);

      lift = await failNext(page, "DELETE", `**/api/albums/${album}`, mode);
      await page.locator("#delAlbum").click();
      await expect(toast(page)).toHaveText("Couldn't delete album");
      await expect(page).toHaveURL(new RegExp(`#/album/${album}$`));
      await lift();
      await page.locator("#delAlbum").click();
      await expect(page).toHaveURL(/#\/albums$/);
      await expect(page.locator(".albCard")).toHaveCount(0);
    });
  });
}
