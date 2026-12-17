import { createRawSnippet } from "svelte";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import Button from "./Button.svelte";
import ConfirmDialog from "./ConfirmDialog.svelte";
import StatusBadge from "./StatusBadge.svelte";

const text = (s: string) =>
  createRawSnippet(() => ({ render: () => `<span>${s}</span>` }));

describe("Button", () => {
  it("renders a type=button with variant and size classes", () => {
    render(Button, {
      variant: "primary",
      size: "sm",
      children: text("Save"),
    });
    const button = screen.getByRole("button", { name: "Save" });
    expect(button.getAttribute("type")).toBe("button");
    expect(button.className).toContain("button primary sm");
  });

  it("renders a link when href is set", () => {
    render(Button, { href: "/agents", icon: "plus", children: text("New") });
    const link = screen.getByRole("link", { name: "New" });
    expect(link.getAttribute("href")).toBe("/agents");
    expect(link.querySelector("svg")).not.toBeNull();
  });

  it("marks icon-only buttons and keeps their aria-label", () => {
    render(Button, { icon: "close", "aria-label": "Close" });
    const button = screen.getByRole("button", { name: "Close" });
    expect(button.classList.contains("icon-only")).toBe(true);
  });
});

describe("StatusBadge", () => {
  it("shows the label with its tone", () => {
    const { container } = render(StatusBadge, {
      tone: "danger",
      label: "Failed",
    });
    expect(screen.getByText("Failed")).toBeTruthy();
    expect(container.querySelector(".status-badge.danger")).not.toBeNull();
  });
});

describe("ConfirmDialog", () => {
  it("confirms and cancels through its buttons", async () => {
    const onconfirm = vi.fn();
    const oncancel = vi.fn();
    render(ConfirmDialog, {
      title: "Delete Nightly?",
      message: "This can’t be undone.",
      confirmLabel: "Delete",
      destructive: true,
      onconfirm,
      oncancel,
    });
    const dialog = screen.getByRole("dialog", { name: "Delete Nightly?" });
    expect(dialog.hasAttribute("open")).toBe(true);
    await fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(onconfirm).toHaveBeenCalledOnce();
    await fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(oncancel).toHaveBeenCalledOnce();
  });

  it("shows the busy label and disables both buttons while busy", () => {
    render(ConfirmDialog, {
      title: "Rotate secret?",
      confirmLabel: "Rotate",
      busyLabel: "Rotating…",
      busy: true,
      onconfirm: () => {},
      oncancel: () => {},
    });
    const confirm = screen.getByRole("button", { name: "Rotating…" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    const cancel = screen.getByRole("button", { name: "Cancel" });
    expect((cancel as HTMLButtonElement).disabled).toBe(true);
  });
});
