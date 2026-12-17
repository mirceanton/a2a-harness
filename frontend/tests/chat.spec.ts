import { expect, test } from "@playwright/test";
import { choose } from "./select";

const VIEWPORTS = [
  { name: "desktop", width: 1320, height: 860, docked: true },
  { name: "tablet-landscape", width: 1164, height: 808, docked: true },
  { name: "tablet-portrait", width: 768, height: 1024, docked: false },
  { name: "phone", width: 390, height: 844, docked: false },
] as const;

for (const vp of VIEWPORTS) {
  test.describe(`chat view, ${vp.name}`, () => {
    test.use({ viewport: { width: vp.width, height: vp.height } });

    test("model chat: tool call, markdown answer, header", async ({ page }) => {
      await page.goto("/chat/c1");
      await expect(
        page.getByRole("heading", { name: "Pods restarting the most" }),
      ).toBeVisible();
      await expect(
        page.getByText("Sonnet 5.5 · kubernetes, prometheus"),
      ).toBeVisible();
      await expect(page.getByText("restarts.png")).toBeVisible();
      const log = page.getByRole("log");
      await expect(
        log.getByText("Which pods restarted the most in the last 24 hours?"),
      ).toBeVisible();
      await expect(log.locator("ol li")).toHaveCount(3);
      const tool = log.locator("details").first();
      await expect(tool).toContainText("kubernetes");
      await expect(tool).toContainText("sort=restarts");
      await tool.locator("summary").click();
      await expect(tool).toContainText("42 pods returned · 180 ms");
      await tool.locator("summary").click();
      await page.screenshot({
        path: `tests/screenshots/${vp.name}/chat-model.png`,
      });
    });

    test("agent chat: findings table and approval card", async ({ page }) => {
      await page.goto("/chat/c2");
      await expect(
        page.getByRole("heading", { name: "NFS mounts failing in media ns" }),
      ).toBeVisible();
      await expect(
        page.getByText("with homelab-team · lead plus 4 agents"),
      ).toBeVisible();
      const findings = page.getByRole("list", {
        name: "Findings from the team",
      });
      await expect(findings.getByRole("listitem")).toHaveCount(3);
      const card = page.getByRole("region", { name: "Approval request" });
      await expect(card).toContainText("gitops-fixer");
      await expect(card).toContainText("Needs approval");
      await expect(card.getByRole("button", { name: "Approve" })).toBeEnabled();
      await expect(page.getByLabel("Message")).toBeDisabled();
      await page.screenshot({
        path: `tests/screenshots/${vp.name}/chat-agent.png`,
      });
      if (vp.name === "phone") {
        // The whole conversation on one tall screen, for comparing against PhoneChat.png.
        await page.setViewportSize({ width: vp.width, height: 1150 });
        await page.screenshot({
          path: `tests/screenshots/${vp.name}/chat-agent-full.png`,
        });
      }
    });
  });
}

test.describe("history sidebar", () => {
  test.use({ viewport: { width: 1320, height: 860 } });

  test("groups chats, marks waiting ones, highlights the open chat and filters", async ({
    page,
  }) => {
    await page.goto("/chat/c2");
    const nav = page.getByRole("navigation", { name: "Primary" });
    for (const group of ["Today", "Yesterday", "This week", "Earlier"]) {
      await expect(nav.getByText(group, { exact: true })).toBeVisible();
    }
    const open = nav.getByRole("link", { name: /NFS mounts failing/ });
    await expect(open).toHaveAttribute("aria-current", "page");
    await expect(
      open.getByRole("img", { name: "Needs approval" }),
    ).toBeVisible();

    const filter = nav.getByLabel("Filter chats");
    expect((await filter.boundingBox())!.width).toBeGreaterThan(100);
    await choose(filter, "Model chats");
    await expect(
      nav.getByRole("link", { name: "Pods restarting the most" }),
    ).toBeVisible();
    await expect(nav.getByRole("link", { name: /NFS mounts/ })).toBeHidden();
    await choose(filter, "homelab-team");
    await expect(nav.getByRole("link", { name: /NFS mounts/ })).toBeVisible();
    await expect(
      nav.getByRole("link", { name: "Pods restarting the most" }),
    ).toBeHidden();
    await choose(filter, "All");

    await nav.getByRole("link", { name: "Pods restarting the most" }).click();
    await expect(page).toHaveURL(/\/chat\/c1$/);
    await expect(
      nav.getByRole("link", { name: "Pods restarting the most" }),
    ).toHaveAttribute("aria-current", "page");
  });
});

test("a streamed answer arrives piece by piece and the composer waits for it", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1320, height: 860 });
  await page.goto("/chat/c3");
  await expect(page.getByText("kustomize build failed")).toBeVisible();
  const log = page.getByRole("log");
  await expect(log.getByText("That error means")).toBeVisible();
  await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
  await expect(page.getByLabel("Message")).toBeDisabled();
  const partial = (await log.textContent())!.length;
  await expect(log.getByText("hasn't synced yet")).toBeVisible({
    timeout: 15_000,
  });
  expect((await log.textContent())!.length).toBeGreaterThan(partial);
  await expect(log.locator("pre code")).toContainText(
    "flux reconcile kustomization media",
  );
  await expect(page.getByRole("button", { name: "Stop" })).toBeHidden();
  await expect(page.getByLabel("Message")).toBeEnabled();
  await page.screenshot({
    path: "tests/screenshots/desktop/chat-streamed.png",
  });
});
