import { expect, test, type Page } from "@playwright/test";

async function openWithWorker(page: Page) {
  await page.goto("/");
  await page.evaluate(() =>
    navigator.serviceWorker.ready.then(() => undefined),
  );
  // The worker does not claim pages already open on first install.
  await page.reload();
  await expect
    .poll(() => page.evaluate(() => !!navigator.serviceWorker.controller))
    .toBe(true);
}

test("the active worker precaches only the app shell and never serves API responses", async ({
  page,
  context,
}) => {
  await openWithWorker(page);
  const api = "**/api/config";
  await context.route(api, (route) =>
    route.fulfill({
      json: { appName: "Online API" },
      headers: { "Cache-Control": "no-store" },
    }),
  );
  const onlineResponse = page.waitForResponse(api);
  expect(
    await page.evaluate(() => fetch("/api/config").then((r) => r.json())),
  ).toEqual({ appName: "Online API" });
  expect((await onlineResponse).fromServiceWorker()).toBe(false);
  await context.unroute(api);

  const shareAPI = "/api/harness.v1.ShareService/GetSharedView";
  await context.route(`**${shareAPI}`, (route) =>
    route.fulfill({ json: { chat: { title: "Online snapshot" } } }),
  );
  const shareResponse = page.waitForResponse(`**${shareAPI}`);
  expect(
    await page.evaluate(async (path) => {
      const response = await fetch(path, {
        method: "POST",
        body: '{"shareId":"offline-example"}',
      });
      return response.json();
    }, shareAPI),
  ).toEqual({ chat: { title: "Online snapshot" } });
  expect((await shareResponse).fromServiceWorker()).toBe(false);
  await context.unroute(`**${shareAPI}`);

  await context.setOffline(true);
  expect(
    await page.evaluate(
      (path) =>
        fetch(path, { method: "POST" }).then(
          () => false,
          () => true,
        ),
      shareAPI,
    ),
  ).toBe(true);
  await expect(
    page.getByRole("status").filter({ hasText: "You’re offline" }),
  ).toBeVisible();
  expect(
    await page.evaluate(() =>
      fetch("/api/config").then(
        () => false,
        () => true,
      ),
    ),
  ).toBe(true);
  expect(
    (await page.reload({ waitUntil: "domcontentloaded" }))?.fromServiceWorker(),
  ).toBe(true);
  await expect(
    page.getByRole("heading", { name: "You’re offline" }),
  ).toBeVisible();

  const paths = await page.evaluate(async () => {
    const names = await caches.keys();
    const entries = await Promise.all(
      names.map(async (name) => (await caches.open(name)).keys()),
    );
    return entries.flat().map((entry) => new URL(entry.url).pathname);
  });
  expect(paths).toContain("/");
  expect(
    paths.filter(
      (path) => path !== "/" && !path.startsWith("/_app/immutable/"),
    ),
  ).toEqual([]);
  await expect(page.goto("/api/auth/callback?code=example")).rejects.toThrow();
  await expect(page.goto("/share/offline-example")).rejects.toThrow();
});

test("an Android-style share POST opens a prefilled new chat without caching the share", async ({
  page,
}) => {
  await openWithWorker(page);
  await page.evaluate(() => {
    const form = document.createElement("form");
    form.action = "/share-target";
    form.method = "POST";
    form.enctype = "multipart/form-data";
    for (const [name, value] of Object.entries({
      title: "An article",
      text: "What do you think?",
      url: "https://example.com/?a=1&b=2",
    })) {
      const input = document.createElement("input");
      input.name = name;
      input.value = value;
      form.append(input);
    }
    document.body.append(form);
    form.submit();
  });
  await expect(page.getByRole("textbox").last()).toHaveValue(
    "An article\n\nWhat do you think?\n\nhttps://example.com/?a=1&b=2",
  );
  expect(new URL(page.url()).hash).toBe("");
  expect(
    await page.evaluate(async () => !!(await caches.match("/share-target"))),
  ).toBe(false);
});

test.describe("iOS Safari", () => {
  test.use({
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
  });

  test("remembers dismissal of the Home Screen hint", async ({ page }) => {
    await page.goto("/");
    const hint = page.getByText("To receive Web Push on iPhone or iPad", {
      exact: false,
    });
    await expect(hint).toBeVisible();
    await page.getByRole("button", { name: "Dismiss" }).click();
    await page.reload();
    await expect(
      page.getByRole("heading", { name: /How can I help/ }),
    ).toBeVisible();
    await expect(hint).toHaveCount(0);
  });
});
