import { afterEach, describe, expect, it, vi } from "vitest";
import { redirect, safeConnectHref } from "./connect-url";

describe("redirect", () => {
  afterEach(() => vi.restoreAllMocks());

  it("follows http(s) authorization URLs only", () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    redirect("https://github.com/login/oauth/authorize?state=x");
    expect(assign).toHaveBeenCalledWith(
      "https://github.com/login/oauth/authorize?state=x",
    );
    for (const bad of [
      "javascript:alert(1)",
      "data:text/html,x",
      "//evil.example",
      "",
      "not a url",
    ]) {
      expect(() => redirect(bad), bad).toThrow();
    }
    expect(assign).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });
});

describe("safeConnectHref", () => {
  const fallback = "/profile/apps?connect=x";
  const origin = window.location.origin;

  it("keeps paths and absolute URLs on this origin", () => {
    expect(safeConnectHref("/profile/apps?connect=github", fallback)).toBe(
      "/profile/apps?connect=github",
    );
    expect(
      safeConnectHref(`${origin}/profile/apps?connect=github`, fallback),
    ).toBe("/profile/apps?connect=github");
  });

  it("returns the parsed path, so an embedded newline cannot smuggle a host", () => {
    expect(safeConnectHref("/\nevil.example", fallback)).toBe("/evil.example");
  });

  it("rejects everything that leaves it", () => {
    for (const bad of [
      "https://evil.example/profile/apps",
      "//evil.example",
      "/\\evil.example",
      "javascript:alert(1)",
      "",
    ]) {
      expect(safeConnectHref(bad, fallback), bad).toBe(fallback);
    }
  });
});
