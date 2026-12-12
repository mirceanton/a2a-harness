import { fireEvent, render } from "@testing-library/svelte";
import { expect, it } from "vitest";
import PickerAvatar from "./PickerAvatar.svelte";

it("renders the catalog icon and falls back on a failed image", async () => {
  const { container } = render(PickerAvatar, {
    name: "navidrome",
    iconUrl: "/api/agents/navidrome/icon",
  });
  const image = container.querySelector("img");
  expect(image?.getAttribute("src")).toBe("/api/agents/navidrome/icon");
  await fireEvent.error(image!);
  expect(container.querySelector("img")).toBeNull();
  expect(container.textContent).toContain("NA");
});
it("uses initials without an icon", () => {
  const { container } = render(PickerAvatar, { name: "truenas" });
  expect(container.querySelector("img")).toBeNull();
  expect(container.textContent).toContain("TR");
});
