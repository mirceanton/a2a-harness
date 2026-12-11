import { expect, test } from "@playwright/test";

const ROUTES = [
  ["home", "/"],
  ["chat", "/chat/c1"],
  ["inbox", "/inbox"],
  ["automations", "/automations"],
  ["agents", "/agents"],
  ["agents-new", "/agents/new"],
  ["teams-new", "/teams/new"],
  ["profile-usage", "/profile"],
  ["profile-settings", "/profile/settings"],
  ["profile-apps", "/profile/apps"],
  ["profile-access", "/profile/access"],
  ["profile-access-mcp", "/profile/access/mcp"],
  ["profile-access-agents", "/profile/access/agents"],
  ["share", "/share/s1"],
] as const;

const VIEWPORTS = [
  { name: "desktop", width: 1440, height: 900, docked: true },
  { name: "tablet-landscape", width: 1024, height: 768, docked: true },
  { name: "tablet-portrait", width: 768, height: 1024, docked: false },
  { name: "phone", width: 390, height: 844, docked: false },
] as const;

for (const vp of VIEWPORTS) {
  test.describe(vp.name, () => {
    test.use({ viewport: { width: vp.width, height: vp.height } });

    for (const [name, path] of ROUTES) {
      test(`${name} renders the shell`, async ({ page }) => {
        await page.goto(path);
        const nav = page.getByRole("navigation", { name: "Primary" }).first();
        await expect(page.getByRole("main")).toBeVisible();
        if (vp.docked) {
          await expect(nav).toBeVisible();
          await expect(
            page.getByRole("button", { name: "Open menu" }),
          ).toBeHidden();
          await expect(nav.getByRole("link", { name: "Inbox" })).toContainText(
            "2",
          );
        } else {
          await expect(nav).toBeHidden();
          await expect(
            page.getByRole("button", { name: "Open menu" }),
          ).toBeVisible();
        }
        await page.screenshot({
          path: `tests/screenshots/${vp.name}/${name}.png`,
        });
      });
    }

    if (!vp.docked) {
      test("drawer opens, navigates and closes", async ({ page }) => {
        await page.goto("/");
        await page.getByRole("button", { name: "Open menu" }).click();
        const drawer = page.getByRole("dialog", { name: "Menu" });
        await expect(drawer).toBeVisible();
        for (const link of await drawer.getByRole("link").all()) {
          const box = await link.boundingBox();
          expect(box?.height).toBeGreaterThanOrEqual(44);
        }
        await page.screenshot({
          path: `tests/screenshots/${vp.name}/drawer.png`,
        });
        await drawer.getByRole("link", { name: "Inbox" }).click();
        await expect(page).toHaveURL(/\/inbox$/);
        await expect(drawer).toBeHidden();
      });
    }
  });
}
