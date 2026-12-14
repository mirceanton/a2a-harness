import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as guard from "../auth/guard";
import {
  describeActionError,
  MAX_TITLE_LENGTH,
  validateTitle,
} from "./actions";

afterEach(() => {
  vi.restoreAllMocks();
});

describe("validateTitle", () => {
  it("accepts a usable title and trims it for length checks", () => {
    expect(validateTitle("A good title")).toBe("");
    expect(validateTitle("  padded  ")).toBe("");
    expect(validateTitle("é".repeat(MAX_TITLE_LENGTH))).toBe("");
  });

  it("rejects empty, whitespace-only and oversized titles", () => {
    expect(validateTitle("")).toContain("empty");
    expect(validateTitle("   ")).toContain("empty");
    expect(validateTitle("é".repeat(MAX_TITLE_LENGTH + 1))).toContain(
      "too long",
    );
  });
});

describe("describeActionError", () => {
  it("passes through the server's own InvalidArgument and FailedPrecondition wording", () => {
    expect(
      describeActionError(
        new ConnectError("the title is empty", Code.InvalidArgument),
        "fallback",
      ),
    ).toBe("the title is empty");
    expect(
      describeActionError(
        new ConnectError(
          "a turn is still running in this chat; cancel it before deleting",
          Code.FailedPrecondition,
        ),
        "fallback",
      ),
    ).toContain("cancel it before deleting");
  });

  it("maps NotFound, Unimplemented and outages to friendly wording", () => {
    expect(
      describeActionError(
        new ConnectError("chat not found", Code.NotFound),
        "f",
      ),
    ).toBe("That chat no longer exists.");
    expect(
      describeActionError(new ConnectError("nope", Code.Unimplemented), "f"),
    ).toContain("Automatic titles aren’t available");
    expect(
      describeActionError(new ConnectError("down", Code.Unavailable), "f"),
    ).toContain("Try again");
    expect(
      describeActionError(new Error("socket hang up"), "Couldn’t do it."),
    ).toBe("Couldn’t do it.");
  });

  it("redirects to login on Unauthenticated and reports nothing", () => {
    const redirect = vi
      .spyOn(guard, "redirectIfUnauthenticated")
      .mockReturnValue(true);
    const message = describeActionError(
      new ConnectError("sign in required", Code.Unauthenticated),
      "fallback",
    );
    expect(message).toBe("");
    expect(redirect).toHaveBeenCalled();
  });
});
