import type { Locator } from "@playwright/test";

/** Pick an option in a lib/ui/Select: open its trigger, click the option. */
export async function choose(trigger: Locator, label: string | RegExp) {
  await trigger.click();
  const name =
    typeof label === "string"
      ? new RegExp(`^${label.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\b`)
      : label;
  await trigger.page().getByRole("option", { name }).first().click();
}
