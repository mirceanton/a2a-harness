import { afterEach, expect, it } from "vitest";
import { focusTrap } from "./focus-trap";

afterEach(() => (document.body.innerHTML = ""));

it("wraps Tab and Shift+Tab inside the node and restores focus on release", () => {
  document.body.innerHTML =
    '<button id="opener">open</button><div id="d"><button id="a">a</button><button id="b">b</button></div>';
  const opener = document.getElementById("opener")!;
  opener.focus();
  const d = document.getElementById("d")!;
  // jsdom has no layout: make every element count as rendered.
  for (const el of document.querySelectorAll("button"))
    (el as HTMLElement).getClientRects = () => [{}] as unknown as DOMRectList;
  const release = focusTrap(d);
  const a = document.getElementById("a")!;
  const b = document.getElementById("b")!;
  expect(document.activeElement).toBe(a);
  b.focus();
  const tab = new KeyboardEvent("keydown", { key: "Tab", cancelable: true });
  document.dispatchEvent(tab);
  expect(tab.defaultPrevented).toBe(true);
  expect(document.activeElement).toBe(a);
  const back = new KeyboardEvent("keydown", {
    key: "Tab",
    shiftKey: true,
    cancelable: true,
  });
  document.dispatchEvent(back);
  expect(document.activeElement).toBe(b);
  release();
  expect(document.activeElement).toBe(opener);
});
