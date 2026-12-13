import { expect, test } from "@playwright/test";

test("creates, copies, views and revokes a read-only share", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto("/chat/c1");
  await page.getByRole("button", { name: "Share", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Share this chat" });
  for (const checkbox of await dialog.getByRole("checkbox").all()) {
    await expect(checkbox).not.toBeChecked();
  }
  await dialog.getByLabel("Tool call details").check();
  await dialog.getByRole("button", { name: "Create link" }).click();
  const link = dialog.getByRole("link", { name: "View" });
  await expect(link).toBeVisible();
  const path = await link.getAttribute("href");
  await dialog.getByRole("button", { name: "Copy link" }).click();
  await expect(dialog.getByRole("status")).toHaveText("Link copied.");
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
    new URL(path!, page.url()).href,
  );
  await link.click();
  const transcript = page.getByRole("list", { name: "Shared conversation" });
  await expect(transcript.getByText("list_pods")).toBeVisible();
  await expect(transcript.getByText(/Loki is the clearest fix/)).toBeVisible();
  await expect(transcript.getByText("restarts.png")).toHaveCount(0);
  await expect(page.getByRole("textbox", { name: "Message" })).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Share", exact: true }),
  ).toHaveCount(0);

  await page.goBack();
  await page.getByRole("button", { name: "Share", exact: true }).click();
  await dialog.getByRole("button", { name: "Revoke" }).click();
  await expect(dialog.getByText("Revoked", { exact: true })).toBeVisible();
  await page.goForward();
  await expect(page.getByRole("alert")).toContainText(
    "invalid or has been revoked",
  );
});
