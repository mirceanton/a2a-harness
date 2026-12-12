import { test, expect } from "@playwright/test";

for (const width of [1280, 1440, 1920]) {
  for (const hidden of [false, true]) {
    test(`chat columns are centered at ${width}, sidebar ${hidden ? "hidden" : "visible"}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/chat/c2");
      await expect(page.getByRole("log")).toBeVisible();
      if (hidden)
        await page.addStyleTag({
          content: ".shell > aside.dock { display:none !important }",
        });
      const area = await page.locator(".chat").boundingBox();
      const column = await page.locator(".timeline > .column").boundingBox();
      const dock = await page
        .locator(".chat > .dock .composer-outer")
        .boundingBox();
      const header = await page.locator(".head-inner").boundingBox();
      expect(area && column && dock && header).toBeTruthy();
      const mid = area!.x + area!.width / 2;
      expect(Math.abs(column!.x + column!.width / 2 - mid)).toBeLessThan(1);
      expect(Math.abs(dock!.x + dock!.width / 2 - mid)).toBeLessThan(1);
      expect(Math.abs(header!.x + header!.width / 2 - mid)).toBeLessThan(1);
      expect(Math.abs(dock!.width - (column!.width - 56))).toBeLessThan(1);
    });
  }
}

test("outside click and Escape close pickers and restore focus", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  const target = page.getByRole("button", { name: /sonnet 5.5/i });
  await target.click();
  await expect(
    page.getByRole("menu", { name: "Model or agent" }),
  ).toBeVisible();
  await page.getByRole("heading", { name: /How can I help/ }).click();
  await expect(page.getByRole("menu", { name: "Model or agent" })).toBeHidden();
  await expect(target).toBeFocused();
  const mcp = page.getByRole("button", { name: /no tools/i });
  await mcp.click();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu", { name: "MCP servers" })).toBeHidden();
  await expect(mcp).toBeFocused();
  const input = page.getByLabel("Message");
  await input.fill("@ho");
  await expect(
    page.getByRole("listbox", { name: "Delegate to an agent" }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("listbox", { name: "Delegate to an agent" }),
  ).toBeHidden();
  await expect(input).toBeFocused();
  await input.fill("@hom");
  await page
    .getByRole("listbox", { name: "Delegate to an agent" })
    .getByRole("option", { name: /homelab-team/ })
    .click();
  await expect(input).toHaveValue("@homelab-team ");
});

test("long phone picker descriptions remain within their rows", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await page.getByRole("button", { name: /sonnet 5.5/i }).click();
  const rows = page
    .locator(".sheet-item")
    .filter({ has: page.locator(".sheet-desc") });
  await expect(rows).not.toHaveCount(0);
  await rows
    .locator(".sheet-desc")
    .evaluateAll((nodes) =>
      nodes.forEach(
        (n) =>
          (n.textContent =
            "A very long agent description with many words that should stay safely inside its own row. ".repeat(
              12,
            )),
      ),
    );
  const boxes = await rows.evaluateAll((nodes) =>
    nodes.map((n) => {
      const r = n.getBoundingClientRect();
      const d = n.querySelector(".sheet-desc")!.getBoundingClientRect();
      return { top: r.top, bottom: r.bottom, descBottom: d.bottom };
    }),
  );
  for (let i = 0; i < boxes.length; i++) {
    expect(boxes[i].descBottom).toBeLessThanOrEqual(boxes[i].bottom + 1);
    if (i) expect(boxes[i].top).toBeGreaterThanOrEqual(boxes[i - 1].bottom - 1);
  }
});
