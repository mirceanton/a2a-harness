import { expect, test } from "@playwright/test";
import { choose } from "./select";

/**
 * The workspace redesign against the mock API: chat
 * library bulk ops, ⌘K search, run history + detail + retry, automations
 * list/detail/edit, agent detail, the personal Inbox and appearance settings.
 */

test.describe("chat library", () => {
  test("filters, renames, archives, restores and deletes chats", async ({
    page,
  }) => {
    await page.goto("/chats");
    await expect(
      page.getByRole("heading", { name: "All chats" }),
    ).toBeVisible();

    // Archived segment shows the archived fixtures.
    await page.getByRole("button", { name: "Archived", exact: true }).click();
    await expect(
      page.getByRole("link", { name: /Old VLAN draft for guest Wi-Fi/ }),
    ).toBeVisible();

    // Back to active: rename the first chat.
    await page.getByRole("button", { name: "Active", exact: true }).click();
    await page
      .getByRole("checkbox", { name: "Select Pods restarting the most" })
      .check();
    await page.getByRole("button", { name: "Rename" }).click();
    const dialog = page.getByRole("dialog", { name: "Rename chats" });
    await dialog.getByRole("textbox").first().fill("Renamed from library");
    await dialog.getByRole("button", { name: "Save titles" }).click();
    await expect(
      page.getByRole("link", { name: /Renamed from library/ }),
    ).toBeVisible();

    // Archive it, find it under Archived, restore it.
    await page
      .getByRole("checkbox", { name: "Select Renamed from library" })
      .check();
    await page.getByRole("button", { name: "Archive", exact: true }).click();
    await expect(
      page.getByRole("link", { name: /Renamed from library/ }),
    ).toBeHidden();
    await page.getByRole("button", { name: "Archived", exact: true }).click();
    await expect(
      page.getByRole("link", { name: /Renamed from library/ }),
    ).toBeVisible();
    await page
      .getByRole("checkbox", { name: "Select Renamed from library" })
      .check();
    await page.getByRole("button", { name: "Restore" }).click();
    await page.getByRole("button", { name: "Active", exact: true }).click();
    await expect(
      page.getByRole("link", { name: /Renamed from library/ }),
    ).toBeVisible();

    // Delete it for good.
    await page
      .getByRole("checkbox", { name: "Select Renamed from library" })
      .check();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const confirm = page.getByRole("dialog", { name: /^Delete \d+ chats?\?$/ });
    await confirm.getByRole("button", { name: "Delete chats" }).click();
    await expect(
      page.getByRole("link", { name: /Renamed from library/ }),
    ).toBeHidden();
  });

  test("an archived chat cannot be continued", async ({ page }) => {
    await page.goto("/chat/c9");
    await expect(page.getByText("This chat is archived.")).toBeVisible();
    await expect(page.getByRole("textbox", { name: "Message" })).toBeHidden();
    await page.getByRole("link", { name: "Restore it from All chats" }).click();
    await expect(page).toHaveURL(/\/chats$/);
  });
});

test.describe("search", () => {
  test("⌘K finds chats by keyword, including archived ones", async ({
    page,
  }) => {
    await page.goto("/");
    // Wait for hydration so the window keydown listener exists.
    await expect(
      page.getByRole("button", { name: /Search chats/ }),
    ).toBeVisible();
    // Headless Chromium reserves Ctrl+K at the browser level, so deliver the
    // shortcut to the page handler directly.
    await page.evaluate(() =>
      window.dispatchEvent(
        new KeyboardEvent("keydown", {
          key: "k",
          ctrlKey: true,
          bubbles: true,
          cancelable: true,
        }),
      ),
    );
    const dialog = page.getByRole("dialog", { name: "Search chats" });
    await expect(dialog).toBeVisible();
    await dialog
      .getByPlaceholder("Search titles, messages, or agents…")
      .fill("vlan guest");
    await expect(
      dialog.getByRole("link", { name: /Old VLAN draft for guest Wi-Fi/ }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
  });
});

test.describe("run history", () => {
  test("metrics, date range, failed filter and run detail", async ({
    page,
  }) => {
    await page.goto("/runs");
    await expect(page.getByText("Run metrics")).toBeVisible();
    await expect(page.getByText("Total runs")).toBeVisible();

    // 30 days includes more runs than 7.
    const rows = page.locator(".runs a");
    const weekly = await rows.count();
    await page.getByRole("button", { name: "Last 30 days" }).click();
    expect(await rows.count()).toBeGreaterThan(weekly);

    // Failure metric filters the list to failed runs.
    await page.getByRole("button", { name: /Filter failed runs/ }).click();
    await expect(
      page.getByRole("heading", { name: "Failed runs" }),
    ).toBeVisible();
    await page
      .getByRole("link", { name: /RouterOS config backup.*Failed/ })
      .click();

    // Run detail: summary, error, activity, read-only transcript.
    await expect(
      page.getByRole("heading", { name: "Run summary" }),
    ).toBeVisible();
    await expect(
      page.getByText("RouterOS API unreachable: connection timed out"),
    ).toBeVisible();
    await expect(page.getByText("Tool call · export_config")).toBeVisible();
    await expect(page.getByText("Read-only")).toBeVisible();
    await expect(page.getByText("Automation prompt")).toBeVisible();

    // Retry starts a new run with the automation's current settings.
    await page.getByRole("button", { name: "Retry run" }).click();
    await expect(page).toHaveURL(/\/runs\/run-test-/);
    await expect(page.getByText("Queued")).toBeVisible();
  });

  test("waiting runs link to the Inbox", async ({ page }) => {
    await page.goto("/runs");
    await page.getByRole("link", { name: /Waiting for approval/ }).click();
    await expect(page).toHaveURL(/\/inbox$/);
  });
});

test.describe("automations", () => {
  test("list → detail → edit preserves the editor", async ({ page }) => {
    await page.goto("/automations");
    await page.getByRole("link", { name: /Nightly cluster health/ }).click();
    await expect(
      page.getByRole("heading", { name: "Nightly cluster health" }),
    ).toBeVisible();
    await expect(page.getByText("Check cluster health")).toBeVisible();
    await expect(page.getByText("Run metrics")).toBeVisible();

    await page.getByRole("link", { name: /Edit automation/ }).click();
    await expect(
      page.getByRole("heading", { name: "Edit automation" }),
    ).toBeVisible();
    // Trigger is immutable on edit.
    await expect(page.getByLabel("Trigger")).toBeDisabled();
    await page.getByLabel(/Prompt template/).fill("Updated nightly prompt");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(page).toHaveURL(/\/automations\/nightly$/);
    await expect(page.getByText("Updated nightly prompt")).toBeVisible();
  });

  test("creates a schedule automation", async ({ page }) => {
    await page.goto("/automations/new");
    // Scope to <main>: the sidebar's rename dialogs also label an input "Name".
    const form = page.getByRole("main");
    await form.getByLabel("Name").fill("Morning inventory");
    await choose(form.getByLabel("Target agent or team"), "rca-agent");
    await form.getByLabel(/Prompt template/).fill("List anything new");
    await page.getByRole("button", { name: "Create automation" }).click();
    await expect(page).toHaveURL(/\/automations\/new-/);
    await expect(
      page.getByRole("heading", { name: "Morning inventory" }),
    ).toBeVisible();
  });
});

test.describe("agent detail", () => {
  test("shows the system prompt, tools and conversations", async ({ page }) => {
    await page.goto("/agents/rca-agent");
    await expect(page.getByText("System prompt")).toBeVisible();
    await expect(page.getByText("MCP servers & tools")).toBeVisible();
    await expect(page.getByText("Your conversations")).toBeVisible();
    const start = page.getByRole("link", { name: /Start chat/ });
    await expect(start).toHaveAttribute("href", "/?agent=rca-agent");
  });
});

test.describe("inbox", () => {
  test("is personal and links approvals to their run", async ({ page }) => {
    await page.goto("/inbox");
    await expect(page.getByText("Needs your attention")).toBeVisible();
    await expect(page.getByRole("button", { name: "All users" })).toBeHidden();
    await page
      .getByRole("link", { name: /View run/ })
      .first()
      .click();
    await expect(page).toHaveURL(/\/inbox\/runs\/run-/);
    await expect(page.getByText("Read-only")).toBeVisible();
    await page.getByRole("link", { name: /Back to Inbox/ }).click();
    await expect(page).toHaveURL(/\/inbox$/);
  });
});

test.describe("appearance", () => {
  test("theme choice applies to the document", async ({ page }) => {
    await page.goto("/profile/settings");
    await page
      .getByRole("group", { name: "Theme" })
      .getByRole("button", { name: "Light" })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await page
      .getByRole("group", { name: "Theme" })
      .getByRole("button", { name: "Dark" })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  });

  test("interface font and UI scale apply to the document", async ({
    page,
  }) => {
    await page.goto("/profile/settings");
    const font = page.getByRole("group", { name: "Interface font" });
    await font.getByRole("button", { name: "Serif" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-font", "serif");
    await font.getByRole("button", { name: "Mono" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-font", "mono");

    const scale = page.getByRole("group", { name: "UI scale" });
    await scale.getByRole("button", { name: "110%" }).click();
    await expect(page.locator("html")).toHaveAttribute("style", /zoom:\s*1\.1/);
    // The scaled UI still fits the viewport.
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      ),
    ).toBe(true);
    await scale.getByRole("button", { name: "125%" }).click();
    await expect(page.locator("html")).toHaveAttribute(
      "style",
      /zoom:\s*1\.25/,
    );

    // Back to defaults: the attribute and the inline zoom are cleared.
    await font.getByRole("button", { name: "System" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-font", "system");
    await scale.getByRole("button", { name: "100%" }).click();
    await expect(page.locator("html")).not.toHaveAttribute("style", /zoom/);
  });
});
