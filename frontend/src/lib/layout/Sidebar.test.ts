import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import Sidebar from "./Sidebar.svelte";

const base = {
  appName: "harness",
  displayName: "mircea",
  pathname: "/",
  inboxCount: 2,
};

describe("Sidebar", () => {
  it("shows primary navigation, the inbox badge and the profile link", () => {
    render(Sidebar, base);
    expect(screen.getByRole("link", { name: /new chat/i })).toHaveProperty(
      "pathname",
      "/",
    );
    expect(screen.getByRole("link", { name: /inbox/i })).toHaveProperty(
      "pathname",
      "/inbox",
    );
    expect(screen.getByLabelText("2 waiting")).toBeTruthy();
    expect(screen.getByRole("link", { name: /automations/i })).toBeTruthy();
    expect(screen.getByRole("link", { name: /agents/i })).toBeTruthy();
    expect(screen.getByRole("link", { name: /mircea/i })).toHaveProperty(
      "pathname",
      "/profile",
    );
  });

  it("hides the badge at zero and marks the current page", () => {
    render(Sidebar, { ...base, inboxCount: 0, pathname: "/agents/new" });
    expect(screen.queryByLabelText(/waiting/)).toBeNull();
    expect(
      screen
        .getByRole("link", { name: /agents/i })
        .getAttribute("aria-current"),
    ).toBe("page");
  });

  it("only offers a close button in drawer mode", async () => {
    const { unmount } = render(Sidebar, base);
    expect(screen.queryByRole("button", { name: /close menu/i })).toBeNull();
    unmount();
    const onclose = vi.fn();
    render(Sidebar, { ...base, onclose });
    await fireEvent.click(screen.getByRole("button", { name: /close menu/i }));
    expect(onclose).toHaveBeenCalled();
  });
});

describe("Sidebar brand icon", () => {
  it("falls back to the letter tile when the icon fails to load", async () => {
    const { container } = render(Sidebar, { ...base, iconUrl: "/missing.svg" });
    const img = container.querySelector("img.logo")!;
    expect(img.getAttribute("src")).toBe("/missing.svg");
    await fireEvent.error(img);
    expect(container.querySelector("img.logo")).toBeNull();
    expect(container.querySelector(".logo.tile")?.textContent?.trim()).toBe(
      "h",
    );
  });
});
