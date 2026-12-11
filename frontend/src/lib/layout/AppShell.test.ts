import { createRawSnippet } from "svelte";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";

vi.mock("$app/navigation", () => ({ afterNavigate: vi.fn() }));
import AppShell from "./AppShell.svelte";
import { pageTitle } from "./nav";

const children = createRawSnippet(() => ({ render: () => "<p>body</p>" }));
const props = {
  appName: "harness",
  displayName: "mircea",
  pathname: "/inbox",
  inboxCount: 1,
  children,
};

describe("AppShell drawer", () => {
  it("is closed and hidden until the menu button is pressed", async () => {
    const { container } = render(AppShell, props);
    const drawer = container.querySelector(".drawer") as HTMLElement;
    expect(drawer.classList.contains("open")).toBe(false);
    expect(drawer.getAttribute("aria-hidden")).toBe("true");

    await fireEvent.click(screen.getByRole("button", { name: "Open menu" }));
    expect(drawer.classList.contains("open")).toBe(true);
    expect(drawer.getAttribute("aria-hidden")).toBe("false");
  });

  it("closes on Escape and on the close button", async () => {
    const { container } = render(AppShell, props);
    const drawer = container.querySelector(".drawer") as HTMLElement;
    await fireEvent.click(screen.getByRole("button", { name: "Open menu" }));
    await fireEvent.keyDown(window, { key: "Escape" });
    expect(drawer.classList.contains("open")).toBe(false);

    await fireEvent.click(screen.getByRole("button", { name: "Open menu" }));
    await fireEvent.click(screen.getByRole("button", { name: "Close menu" }));
    expect(drawer.classList.contains("open")).toBe(false);
  });

  it("titles the top bar per route", () => {
    expect(pageTitle("/inbox", "harness")).toBe("Inbox");
    expect(pageTitle("/agents/new", "harness")).toBe("New agent");
    expect(pageTitle("/profile/access/mcp", "harness")).toBe("Profile");
    expect(pageTitle("/chat/1", "harness")).toBe("harness");
  });
});
