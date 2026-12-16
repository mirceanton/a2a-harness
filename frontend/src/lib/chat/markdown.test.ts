import DOMPurify from "dompurify";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderInline, renderMarkdown, setImageOrigins } from "./markdown";

function dom(md: string): HTMLElement {
  const el = document.createElement("div");
  el.innerHTML = renderMarkdown(md);
  return el;
}

describe("renderMarkdown", () => {
  it("renders the formatting agents use", () => {
    const el = dom(
      "1. `loki/loki-0`: **17** restarts\n2. second\n\n```sh\nflux reconcile\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |",
    );
    expect(el.querySelector("ol")?.children).toHaveLength(2);
    expect(el.querySelector("li code")?.textContent).toBe("loki/loki-0");
    expect(el.querySelector("strong")?.textContent).toBe("17");
    expect(el.querySelector("pre code.language-sh")?.textContent).toContain(
      "flux reconcile",
    );
    expect(el.querySelector("table td")?.textContent).toBe("1");
  });

  it("never lets untrusted HTML through", () => {
    const el = dom(
      [
        "<script>alert(1)</script>",
        '<img src=x onerror="alert(1)">',
        '<iframe src="https://evil.example"></iframe>',
        '<a href="javascript:alert(1)">click</a>',
        "[md](javascript:alert(1))",
        "![tracker](https://evil.example/pixel.png)",
        '<div style="position:fixed" onclick="x()">overlay</div>',
        '<form action="https://evil.example"><input name=pw></form>',
      ].join("\n\n"),
    );
    for (const tag of ["script", "img", "iframe", "form", "input", "style"]) {
      expect(el.querySelector(tag), tag).toBeNull();
    }
    expect(el.querySelector("[onerror], [onclick], [style]")).toBeNull();
    expect(el.querySelector('a[href^="javascript"]')).toBeNull();
    // Shown as text, so the reader can see what the agent wrote.
    expect(el.textContent).toContain("<script>alert(1)</script>");
  });

  it("opens links safely", () => {
    const a = dom("[docs](https://example.com/x)").querySelector("a")!;
    expect(a.getAttribute("href")).toBe("https://example.com/x");
    expect(a.target).toBe("_blank");
    expect(a.rel).toBe("noopener noreferrer");
  });

  it("keeps only language classes on code", () => {
    const html = renderMarkdown('```"><b onmouseover=x>\nhi\n```');
    expect(html).not.toContain("onmouseover=");
  });
});

describe("renderMarkdown images", () => {
  const ORIGIN = "https://s3.eu-central-003.backblazeb2.com";
  const url = `${ORIGIN}/harness-attachments/renders/abc.png?X-Amz-Signature=deadbeef`;

  afterEach(() => setImageOrigins([]));

  it("renders images from allowlisted origins", () => {
    setImageOrigins([ORIGIN]);
    const img = dom(`![chart](${url})`).querySelector("img");
    expect(img).not.toBeNull();
    expect(img!.getAttribute("src")).toBe(url);
    expect(img!.getAttribute("alt")).toBe("chart");
    expect(img!.getAttribute("loading")).toBe("lazy");
    expect(img!.getAttribute("referrerpolicy")).toBe("no-referrer");
  });

  it("keeps the title attribute", () => {
    setImageOrigins([ORIGIN]);
    const img = dom(`![chart](${url} "the title")`).querySelector("img");
    expect(img!.getAttribute("title")).toBe("the title");
  });

  it("strips images from other origins and shows the alt text", () => {
    setImageOrigins([ORIGIN]);
    const el = dom("![tracker](https://evil.example/pixel.png)");
    expect(el.querySelector("img")).toBeNull();
    expect(el.textContent).toContain("tracker");
  });

  it("strips all images when no origins are configured", () => {
    const el = dom(`![chart](${url})`);
    expect(el.querySelector("img")).toBeNull();
    expect(el.textContent).toContain("chart");
  });

  it("shows raw HTML img tags as text, never as elements", () => {
    setImageOrigins([ORIGIN]);
    const el = dom(
      `<img src="${url}" onerror="alert(1)" style="position:fixed">`,
    );
    expect(el.querySelector("img")).toBeNull();
    expect(el.querySelector("[onerror], [style]")).toBeNull();
    expect(el.textContent).toContain("<img");
  });

  const lookalikes = [
    "https://s3.eu-central-003.backblazeb2.com.evil.example/x.png",
    "https://evil.example/s3.eu-central-003.backblazeb2.com/x.png",
    "https://s3.eu-central-003.backblazeb2.com@evil.example/x.png",
    "http://s3.eu-central-003.backblazeb2.com/x.png",
    "https://s3.eu-central-003.backblazeb2.com:8443/x.png",
    "https://sub.s3.eu-central-003.backblazeb2.com/x.png",
    "/renders/x.png",
    "renders/x.png",
    "javascript:alert(1)",
    "data:image/png;base64,aGVsbG8=",
  ];

  it("rejects lookalike and unverifiable srcs in markdown", () => {
    setImageOrigins([ORIGIN]);
    for (const src of lookalikes) {
      const el = dom(`![x](${src})`);
      expect(el.querySelector("img"), src).toBeNull();
    }
  });

  // The DOMPurify hook is the second gate: even a permissive tag/attribute allowlist must not let
  // an off-allowlist img through (defence in depth for any future caller that sanitises raw HTML).
  it("the DOMPurify hook strips imgs whose src origin is not allowed", () => {
    setImageOrigins([ORIGIN]);
    const sanitize = (src: string) =>
      DOMPurify.sanitize(`<img src="${src}">`, {
        ALLOWED_TAGS: ["img"],
        ALLOWED_ATTR: ["src"],
      });
    expect(sanitize(url)).toContain("<img");
    for (const src of [...lookalikes, "https://evil.example/x.png"]) {
      expect(sanitize(src), src).not.toContain("<img");
    }
  });

  it("normalises allowlist entries and ignores invalid ones", () => {
    setImageOrigins([
      `${ORIGIN}/some/path`,
      "not a url",
      "ftp://x.example",
      "",
    ]);
    const el = dom(`![chart](${url})`);
    expect(el.querySelector("img")).not.toBeNull();
  });

  // The bundler inlines this module into several chunks (layout vs chat). A fresh module instance
  // must still see origins set through another instance, or the setter never reaches the renderer.
  it("shares the allowlist across duplicated module instances", async () => {
    setImageOrigins([ORIGIN]);
    vi.resetModules();
    const fresh = await import("./markdown");
    const el = document.createElement("div");
    el.innerHTML = fresh.renderMarkdown(`![chart](${url})`);
    expect(el.querySelector("img")).not.toBeNull();
  });

  it("renderInline strips images even from allowed origins", () => {
    setImageOrigins([ORIGIN]);
    const el = document.createElement("div");
    el.innerHTML = renderInline(`![chart](${url})`);
    expect(el.querySelector("img")).toBeNull();
  });
});

describe("renderInline", () => {
  it("keeps code spans and drops block markup", () => {
    const el = document.createElement("div");
    el.innerHTML = renderInline(
      "Export `/mnt/tank/media` <script>x</script> **now**",
    );
    expect(el.querySelector("code")?.textContent).toBe("/mnt/tank/media");
    expect(el.querySelector("script, p")).toBeNull();
    expect(el.querySelector("strong")?.textContent).toBe("now");
  });
});
