import { expect, test } from "@playwright/test";

const VIEWPORTS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "phone", width: 390, height: 844 },
] as const;

for (const vp of VIEWPORTS) {
  test.describe(vp.name, () => {
    test.use({ viewport: { width: vp.width, height: vp.height } });

    test("home page composer with picker open", async ({ page }) => {
      await page.goto("/");
      await page.getByRole("main").waitFor();
      // Click the target picker to open it
      const targetBtn = page.getByRole("button", { name: /sonnet 5.5/i });
      await targetBtn.waitFor({ timeout: 5000 });
      await targetBtn.click();
      // Wait for picker to appear
      await page.waitForTimeout(300);
      await page.screenshot({
        path: `tests/screenshots/${vp.name}/composer-picker-open.png`,
        fullPage: true,
      });
      // Verify picker content
      await expect(
        page.getByRole("menuitemradio", { name: /opus 5.5/i }),
      ).toBeVisible();
      await expect(
        page.getByRole("menuitemradio", { name: /homelab-team/i }),
      ).toBeVisible();
    });

    test("home page composer with MCP picker open", async ({ page }) => {
      await page.goto("/");
      await page.getByRole("main").waitFor();
      // Click the MCP picker
      const mcpBtn = page.getByRole("button", { name: /no tools/i });
      await mcpBtn.waitFor({ timeout: 5000 });
      await mcpBtn.click();
      await page.waitForTimeout(300);
      await page.screenshot({
        path: `tests/screenshots/${vp.name}/composer-mcp-open.png`,
        fullPage: true,
      });
      await expect(
        page.getByRole("menuitemcheckbox", { name: /kubernetes/i }),
      ).toBeVisible();
    });
  });
}
