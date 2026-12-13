/// <reference lib="webworker" />

import { expect, test } from "@playwright/test";

// Use full Chromium so persistent notifications have a platform implementation.
test.use({ channel: "chromium" });

test("Approve from a Web Push notification uses the browser session to decide an approval", async ({
  page,
  context,
}, testInfo) => {
  test.skip(
    !testInfo.config.metadata.pushFixture,
    "requires the PostgreSQL-backed fixture",
  );
  await context.grantPermissions(["notifications"], {
    origin: "http://localhost:4173",
  });
  const cdp = await context.newCDPSession(page);
  const registration = new Promise<string>((resolve) => {
    cdp.on("ServiceWorker.workerRegistrationUpdated", ({ registrations }) => {
      const current = registrations.find((r) => !r.isDeleted);
      if (current) resolve(current.registrationId);
    });
  });
  await cdp.send("ServiceWorker.enable");
  await page.goto("/");
  await page.evaluate(() =>
    navigator.serviceWorker.ready.then(() => undefined),
  );
  await page.reload();
  const { chatId, approvalId } = await page.evaluate(async () => {
    const response = await fetch("/api/test-push/session", { method: "POST" });
    if (!response.ok) throw new Error("Could not start browser session");
    return response.json() as Promise<{ chatId: string; approvalId: string }>;
  });
  expect(
    (await context.cookies()).some(
      (c) =>
        c.name === "__Host-harness_session" &&
        c.httpOnly &&
        c.secure &&
        c.sameSite === "Strict",
    ),
  ).toBe(true);

  const readApproval = () =>
    page.evaluate(async (id) => {
      const response = await fetch("/api/harness.v1.InboxService/GetApproval", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Connect-Protocol-Version": "1",
        },
        body: JSON.stringify({ approvalId: id }),
      });
      if (!response.ok)
        throw new Error(`GetApproval failed: ${response.status}`);
      return (await response.json()).approval.state as string;
    }, approvalId);
  expect(await readApproval()).toBe("APPROVAL_STATE_PENDING");

  const path = `/chat/${chatId}`;
  await page.goto(path);
  await cdp.send("ServiceWorker.deliverPushMessage", {
    origin: new URL(page.url()).origin,
    registrationId: await registration,
    data: JSON.stringify({ title: "Approval needed", path, approvalId }),
  });
  await expect
    .poll(() =>
      page.evaluate(async () => {
        const sw = await navigator.serviceWorker.ready;
        return (await sw.getNotifications()).map((n) => n.title);
      }),
    )
    .toContain("Approval needed");
  const [worker] = context.serviceWorkers();
  await worker.evaluate(async () => {
    const sw = self as unknown as ServiceWorkerGlobalScope;
    const [notification] = await sw.registration.getNotifications();
    const actions = (
      notification as Notification & { actions: { action: string }[] }
    ).actions;
    if (!actions.some((a) => a.action === "approve"))
      throw new Error("Missing Approve action");
    const click = new NotificationEvent("notificationclick", {
      notification,
      action: "approve",
    });
    // Let the test wait for the real listener's asynchronous work on this synthetic click.
    const work: Promise<unknown>[] = [];
    Object.defineProperty(click, "waitUntil", {
      value: (promise: Promise<unknown>) => work.push(promise),
    });
    sw.dispatchEvent(click);
    await Promise.all(work);
  });
  expect(await readApproval()).toBe("APPROVAL_STATE_APPROVED");
  expect(new URL(page.url()).pathname).toBe(path);
  expect(context.pages()).toHaveLength(1);
});
