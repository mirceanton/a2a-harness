import { expect, test, type Page } from "@playwright/test";

// T39: phone and tablet layouts. Structure assertions (drawer vs dock, sheet vs popover, composer
// pinned to the bottom, 44px tap targets) plus screenshots of the key screens under
// tests/screenshots/mobile/<viewport>/ to compare against the Phone* and Tablet* mockups.

const VIEWPORTS = [
  { name: "phone", width: 390, height: 844, docked: false, phone: true },
  {
    name: "tablet-portrait",
    width: 820,
    height: 1180,
    docked: false,
    phone: false,
  },
  {
    name: "tablet-landscape",
    width: 1180,
    height: 820,
    docked: true,
    phone: false,
  },
] as const;

const SCREENS = [
  ["home", "/"],
  ["chat", "/chat/c2"],
  ["chat-model", "/chat/c1"],
  ["inbox", "/inbox"],
  ["automations", "/automations"],
  ["agents", "/agents"],
  ["profile-usage", "/profile"],
  ["profile-settings", "/profile/settings"],
  ["profile-apps", "/profile/apps"],
] as const;

/** Elements that are interactive and visible but smaller than 44px in either direction. */
async function smallTargets(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const out: string[] = [];
    const sel =
      'a[href],button,input,select,textarea,summary,[role="button"],[role="menuitem"],[role="menuitemradio"],[role="menuitemcheckbox"],[role="switch"]';
    for (const el of document.querySelectorAll<HTMLElement>(sel)) {
      if (el.closest("[inert],[hidden]") || el.matches(":disabled")) continue;
      const style = getComputedStyle(el);
      if (style.visibility === "hidden" || style.display === "none") continue;
      let box = el;
      // Checkboxes, radios and switches are operated through their label.
      if (el instanceof HTMLInputElement && /checkbox|radio/.test(el.type))
        box = el.closest("label") ?? el;
      const r = box.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      // Links inside a sentence are exempt (WCAG 2.5.8 inline exception).
      if (el instanceof HTMLAnchorElement && style.display === "inline") {
        const parent = el.parentElement;
        if (
          parent &&
          (parent.textContent ?? "").trim() !== el.textContent?.trim()
        )
          continue;
      }
      if (r.height < 43.5 || r.width < 43.5) {
        const name = el.getAttribute("aria-label") ?? el.textContent ?? "";
        out.push(
          `${el.tagName.toLowerCase()} "${name.trim().slice(0, 30)}" ${Math.round(r.width)}x${Math.round(r.height)}`,
        );
      }
    }
    return out;
  });
}

for (const vp of VIEWPORTS) {
  test.describe(vp.name, () => {
    test.use({
      viewport: { width: vp.width, height: vp.height },
      hasTouch: true,
      isMobile: true,
    });

    for (const [name, path] of SCREENS) {
      test(`${name}: shell structure, 44px tap targets, screenshot`, async ({
        page,
      }) => {
        await page.goto(path);
        await expect(page.getByRole("main").first()).toBeVisible();
        const nav = page.getByRole("navigation", { name: "Primary" }).first();
        const menu = page.getByRole("button", { name: "Open menu" });
        // The profile screens are a full-page modal over the shell.
        if (!path.startsWith("/profile")) {
          if (vp.docked) {
            await expect(nav).toBeVisible();
            await expect(menu).toBeHidden();
          } else {
            await expect(nav).toBeHidden();
            await expect(menu).toBeVisible();
          }
        }
        if (name === "inbox") {
          const approvals = page.locator(".inbox .cards > div");
          await expect(approvals).toHaveCount(2);
          await expect(
            page.getByRole("link", { name: /Nightly cluster health/ }),
          ).toBeVisible();
          // Read both boxes in the same layout pass; the admin controls can still be loading.
          const [first, second] = await approvals.evaluateAll((cards) =>
            cards.map((card) => {
              const { x, y } = card.getBoundingClientRect();
              return { x, y };
            }),
          );
          if (vp.phone) {
            expect(first.x).toBe(second.x);
            expect(second.y).toBeGreaterThan(first.y);
          } else {
            expect(first.y).toBe(second.y);
            expect(second.x).toBeGreaterThan(first.x);
          }
        }
        if (name === "chat") {
          await expect(
            page.getByText("Approval needed · gitops-fixer"),
          ).toBeVisible();
          await expect(
            page.getByRole("button", { name: "Approve", exact: true }),
          ).toBeVisible();
        }
        // No sideways scroll at any size.
        expect(
          await page.evaluate(
            () =>
              document.documentElement.scrollWidth <=
              document.documentElement.clientWidth,
          ),
        ).toBe(true);
        await page.waitForTimeout(300);
        await page.screenshot({
          path: `tests/screenshots/mobile/${vp.name}/${name}.png`,
        });
        expect(await smallTargets(page)).toEqual([]);
      });
    }

    if (!vp.docked) {
      test("drawer: slides in with a backdrop, traps focus, closes on Escape and backdrop", async ({
        page,
      }) => {
        await page.goto("/");
        const menu = page.getByRole("button", { name: "Open menu" });
        const drawer = page.getByRole("dialog", { name: "Menu" });
        await expect(drawer).toBeHidden();
        await menu.click();
        await expect(drawer).toBeVisible();
        const backdrop = page.getByTestId("drawer-backdrop");
        await expect(backdrop).toBeVisible();
        const composer = page.locator("main textarea");
        expect(
          await composer.evaluate((el) => {
            el.focus();
            return el === document.activeElement;
          }),
        ).toBe(false);
        // Wait for the slide-in transition to settle.
        await expect.poll(async () => (await drawer.boundingBox())?.x).toBe(0);
        const box = (await drawer.boundingBox())!;
        expect(box.height).toBe(vp.height);
        expect(box.width).toBeLessThanOrEqual(vp.width * 0.85 + 1);
        await expect
          .poll(() =>
            drawer.evaluate((d) => d.contains(document.activeElement)),
          )
          .toBe(true);
        // Tab never leaves the drawer, in either direction.
        for (let i = 0; i < 25; i++) {
          await page.keyboard.press("Tab");
          expect(
            await drawer.evaluate((d) => d.contains(document.activeElement)),
          ).toBe(true);
        }
        for (let i = 0; i < 5; i++) {
          await page.keyboard.press("Shift+Tab");
          expect(
            await drawer.evaluate((d) => d.contains(document.activeElement)),
          ).toBe(true);
        }
        await page.screenshot({
          path: `tests/screenshots/mobile/${vp.name}/drawer.png`,
        });
        expect(
          (await smallTargets(page)).filter((t) => !t.includes("Open menu")),
        ).toEqual([]);
        await page.keyboard.press("Escape");
        await expect(drawer).toBeHidden();
        await expect(menu).toBeFocused();
        await menu.click();
        await expect(drawer).toBeVisible();
        await page.mouse.click(vp.width - 5, vp.height / 2);
        await expect(drawer).toBeHidden();
        await expect(menu).toBeFocused();
        await menu.click();
        await expect(drawer).toBeVisible();
        await page.setViewportSize({ width: 1180, height: 820 });
        await expect(
          page.getByRole("navigation", { name: "Primary" }),
        ).toBeVisible();
        await expect(page.getByRole("main")).toBeVisible();
        await expect(backdrop).toHaveCount(0);
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await expect(menu).toBeVisible();
        await expect(drawer).toBeHidden();
      });
    }

    test("composer sits at the bottom of the viewport", async ({ page }) => {
      await page.goto("/chat/c1");
      const composer = page.locator(".dock .composer-outer");
      await expect(composer).toBeVisible();
      const box = (await composer.boundingBox())!;
      expect(box.y + box.height).toBeLessThanOrEqual(vp.height);
      expect(vp.height - (box.y + box.height)).toBeLessThan(48);
      // The visible viewport shrinking (the on-screen keyboard with
      // interactive-widget=resizes-content) keeps the composer on screen.
      await page.setViewportSize({ width: vp.width, height: 480 });
      const shrunk = (await composer.boundingBox())!;
      expect(shrunk.y + shrunk.height).toBeLessThanOrEqual(480);
      expect(480 - (shrunk.y + shrunk.height)).toBeLessThan(48);
    });

    test(
      vp.phone
        ? "model and agent picker is a bottom sheet"
        : "model and agent picker is a popover",
      async ({ page }) => {
        await page.goto("/");
        await page.getByRole("button", { name: /sonnet 5.5/i }).click();
        await page.waitForTimeout(200);
        if (vp.phone) {
          const sheet = page.getByRole("dialog", {
            name: "Choose a model or agent",
          });
          await expect(sheet).toBeVisible();
          const box = (await sheet.boundingBox())!;
          expect(box.x).toBe(0);
          expect(box.width).toBe(vp.width);
          expect(Math.round(box.y + box.height)).toBe(vp.height);
          await expect(
            page.getByRole("menu", { name: "Model or agent" }),
          ).toHaveCount(0);
        } else {
          const menu = page.getByRole("menu", { name: "Model or agent" });
          await expect(menu).toBeVisible();
          const box = (await menu.boundingBox())!;
          expect(box.width).toBeLessThan(vp.width);
          await expect(
            page.getByRole("dialog", { name: /Choose/ }),
          ).toHaveCount(0);
        }
        expect(await smallTargets(page)).toEqual([]);
        await page.screenshot({
          path: `tests/screenshots/mobile/${vp.name}/picker.png`,
        });
      },
    );

    test(
      vp.phone
        ? "share dialog is a bottom sheet; the shared view fits and has 44px targets"
        : "share dialog is a centred dialog; the shared view fits and has 44px targets",
      async ({ page }) => {
        await page.goto("/chat/c1");
        await page.getByRole("button", { name: "Share", exact: true }).click();
        const dialog = page.getByRole("dialog", { name: "Share this chat" });
        await expect(dialog).toBeVisible();
        await dialog.getByLabel("Tool call details").check();
        await dialog.getByRole("button", { name: "Create link" }).click();
        const link = dialog.getByRole("link", { name: "View" });
        await expect(link).toBeVisible();
        const box = (await dialog.boundingBox())!;
        if (vp.phone) {
          expect(box.x).toBe(0);
          expect(box.width).toBe(vp.width);
          expect(Math.round(box.y + box.height)).toBe(vp.height);
        } else {
          expect(box.width).toBeLessThan(vp.width);
          expect(box.y + box.height).toBeLessThan(vp.height);
        }
        expect(
          await page.evaluate(
            () =>
              document.documentElement.scrollWidth <=
              document.documentElement.clientWidth,
          ),
        ).toBe(true);
        const inDialog = await dialog.evaluate((d) => {
          const out: string[] = [];
          for (const el of d.querySelectorAll<HTMLElement>(
            "a[href],button,input,select,textarea,summary",
          )) {
            const target =
              el instanceof HTMLInputElement && el.type === "checkbox"
                ? (el.closest("label") ?? el)
                : el;
            const r = target.getBoundingClientRect();
            if (r.width && (r.height < 43.5 || r.width < 43.5))
              out.push(
                `${el.tagName} ${Math.round(r.width)}x${Math.round(r.height)}`,
              );
          }
          return out;
        });
        expect(inDialog).toEqual([]);
        await page.screenshot({
          path: `tests/screenshots/mobile/${vp.name}/share-dialog.png`,
        });
        await link.click();
        const transcript = page.getByRole("list", {
          name: "Shared conversation",
        });
        await expect(transcript.getByText("list_pods")).toBeVisible();
        await expect(page.getByText("Read-only snapshot")).toBeVisible();
        expect(
          await page.evaluate(
            () =>
              document.documentElement.scrollWidth <=
              document.documentElement.clientWidth,
          ),
        ).toBe(true);
        await page.waitForTimeout(300);
        await page.screenshot({
          path: `tests/screenshots/mobile/${vp.name}/share-view.png`,
        });
        expect(await smallTargets(page)).toEqual([]);
      },
    );
  });
}

test.describe("viewport meta", () => {
  test("covers the screen and lets the keyboard resize the content", async ({
    page,
  }) => {
    await page.goto("/");
    const content = await page
      .locator('meta[name="viewport"]')
      .getAttribute("content");
    expect(content).toContain("viewport-fit=cover");
    expect(content).toContain("interactive-widget=resizes-content");
  });
});
