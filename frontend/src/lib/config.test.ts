import { describe, expect, it, vi } from "vitest";
import { DEFAULT_CONFIG, applyBranding, loadConfig } from "./config";

const respond = (body: unknown, ok = true) =>
  (async () => ({ ok, json: async () => body })) as unknown as typeof fetch;

describe("config", () => {
  it("merges the backend response over defaults", async () => {
    const fetch = vi.fn(
      respond({ appName: "Lab", iconUrl: "/api/branding/icon.svg" }),
    );
    const cfg = await loadConfig(fetch);
    expect(fetch).toHaveBeenCalledWith("/api/config", {
      credentials: "same-origin",
    });
    expect(cfg).toMatchObject({
      appName: "Lab",
      iconUrl: "/api/branding/icon.svg",
      customCssUrl: "/api/branding/custom.css",
    });
  });

  it("passes imageOrigins through", async () => {
    const cfg = await loadConfig(
      respond({
        appName: "Lab",
        imageOrigins: ["https://s3.eu-central-003.backblazeb2.com"],
      }),
    );
    expect(cfg.imageOrigins).toEqual([
      "https://s3.eu-central-003.backblazeb2.com",
    ]);
  });

  it("falls back to defaults on failure", async () => {
    expect(await loadConfig(respond({}, false))).toEqual(DEFAULT_CONFIG);
    expect(
      await loadConfig((async () =>
        Promise.reject(new Error("x"))) as unknown as typeof fetch),
    ).toEqual(DEFAULT_CONFIG);
  });

  it("applies title, icon and stylesheet once", () => {
    const cfg = {
      appName: "Lab",
      iconUrl: "/i.svg",
      customCssUrl: "/api/branding/custom.css",
    };
    applyBranding(cfg);
    applyBranding(cfg);
    expect(document.title).toBe("Lab");
    expect(document.querySelectorAll("link#branding-css")).toHaveLength(1);
    expect(document.getElementById("branding-css")?.getAttribute("href")).toBe(
      "/api/branding/custom.css",
    );
    expect(document.getElementById("branding-icon")?.getAttribute("href")).toBe(
      "/i.svg",
    );
  });
});
