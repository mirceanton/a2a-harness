import { expect, test } from "@playwright/test";

test("keyboard preview docks beside chat and becomes modal on mobile", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1320, height: 850 });
  await page.goto("/chat/c1");
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach files" }).click();
  await (
    await chooser
  ).setFiles([
    {
      name: "notes.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("<script>unsafe()</script>"),
    },
    {
      name: "pixel.png",
      mimeType: "image/png",
      buffer: Buffer.from(
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
        "base64",
      ),
    },
    {
      name: "invalid.png",
      mimeType: "image/png",
      buffer: Buffer.from("<svg onload='alert(1)'/>"),
    },
  ]);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const chip = page.getByRole("button", { name: /notes.txt/ });
  await chip.press("Enter");
  const dialog = page.getByRole("dialog", { name: /notes.txt/ });
  await expect(dialog).toContainText("<script>unsafe()</script>");
  const chat = await page.getByRole("log").boundingBox();
  expect(chat!.x + chat!.width).toBeLessThanOrEqual(
    (await dialog.boundingBox())!.x + 1,
  );
  await page.setViewportSize({ width: 360, height: 720 });
  await expect(page.locator("dialog:modal")).toBeVisible();
  await expect(
    dialog.getByRole("button", { name: "Close preview" }),
  ).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(dialog.getByRole("link", { name: "Download" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(chip).toBeFocused();
  await page.getByRole("button", { name: /pixel.png/ }).click();
  await expect(page.getByRole("dialog").getByRole("img")).toHaveJSProperty(
    "naturalWidth",
    1,
  );
  await page.getByRole("button", { name: "Close preview" }).click();
  await page.getByRole("button", { name: /invalid.png/ }).click();
  await expect(page.getByRole("dialog")).toContainText(
    "Couldn’t load the preview",
  );
  await expect(page.getByRole("link", { name: "Download" })).toHaveAttribute(
    "download",
    "invalid.png",
  );
});
