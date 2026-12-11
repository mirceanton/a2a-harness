import { expect, test } from "@playwright/test";

test.use({ viewport: { width: 1320, height: 860 } });

test("a first message from home creates the chat, sends it and opens a streaming chat", async ({
  page,
}) => {
  await page.goto("/");
  await page.screenshot({ path: "tests/screenshots/desktop/home.png" });
  await page.getByLabel("Message").fill("Why is the NAS slow tonight?");
  await page.getByRole("button", { name: "Send" }).click();

  await expect(page).toHaveURL(/\/chat\/n\d+$/);
  const log = page.getByRole("log");
  await expect(log.getByText("Why is the NAS slow tonight?")).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Why is the NAS slow tonight?" }),
  ).toBeVisible();
  await expect(
    log.getByText(/This is a mocked reply, streamed in pieces/),
  ).toBeVisible({ timeout: 15_000 });
  // The new chat shows up in the history, highlighted.
  const nav = page.getByRole("navigation", { name: "Primary" });
  await expect(
    nav.getByRole("link", { name: "Why is the NAS slow tonight?" }),
  ).toHaveAttribute("aria-current", "page");
});

test("a leading @agent picks the agent and the chat opens with it", async ({
  page,
}) => {
  await page.goto("/");
  const box = page.getByLabel("Message");
  await box.fill("@");
  const list = page.getByRole("listbox", { name: "Delegate to an agent" });
  await expect(list).toBeVisible();
  // The suggestions read "@name", with a plain at-sign.
  await expect(list.getByRole("option").first()).toContainText(
    /^\s*[A-Z]{2}\s*@/,
  );
  await page.screenshot({ path: "tests/screenshots/desktop/home-mention.png" });
  await list.getByRole("option", { name: /@gitops-fixer/ }).click();
  await box.fill("@gitops-fixer open a PR for the srcnat fix");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page).toHaveURL(/\/chat\/n\d+$/);
  await expect(page.getByText("with gitops-fixer")).toBeVisible();
});
