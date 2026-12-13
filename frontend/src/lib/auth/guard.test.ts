import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import { takeSharedDraft } from "#lib/pwa/share.ts";
import {
  isUnauthenticated,
  loginUrl,
  redirectIfUnauthenticated,
} from "./guard";

const loc = { pathname: "/chat/abc", search: "?q=1 2", hash: "#m3" };

describe("auth guard", () => {
  it("builds an encoded login url", () => {
    expect(loginUrl("/chat/abc?x=1&y=2")).toBe(
      "/api/auth/login?return_to=%2Fchat%2Fabc%3Fx%3D1%26y%3D2",
    );
  });

  it("redirects to login with the current path on unauthenticated", () => {
    const navigate = vi.fn();
    const err = new ConnectError("no session", Code.Unauthenticated);
    expect(redirectIfUnauthenticated(err, loc, navigate)).toBe(true);
    expect(navigate).toHaveBeenCalledWith(
      "/api/auth/login?return_to=" + encodeURIComponent("/chat/abc?q=1 2#m3"),
    );
  });

  it("keeps a shared draft for this tab without adding it to the login URL", () => {
    const navigate = vi.fn();
    const err = new ConnectError("no session", Code.Unauthenticated);
    redirectIfUnauthenticated(
      err,
      { pathname: "/", search: "", hash: "#share:text=Shared+draft" },
      navigate,
    );
    expect(navigate).toHaveBeenCalledWith(loginUrl("/"));
    expect(takeSharedDraft("")).toBe("Shared draft");
    expect(takeSharedDraft("")).toBe("");
  });

  it("returns an anonymous viewer to the shared chat after sign-in", () => {
    const navigate = vi.fn();
    redirectIfUnauthenticated(
      new ConnectError("sign in required", Code.Unauthenticated),
      { pathname: "/share/example", search: "", hash: "" },
      navigate,
    );
    expect(navigate).toHaveBeenCalledWith(loginUrl("/share/example"));
  });

  it.each([
    new ConnectError("denied", Code.PermissionDenied),
    new ConnectError("down", Code.Unavailable),
    new Error("network"),
  ])("does not redirect on other errors (%s)", (err) => {
    const navigate = vi.fn();
    expect(redirectIfUnauthenticated(err, loc, navigate)).toBe(false);
    expect(navigate).not.toHaveBeenCalled();
    expect(isUnauthenticated(err)).toBe(false);
  });
});
