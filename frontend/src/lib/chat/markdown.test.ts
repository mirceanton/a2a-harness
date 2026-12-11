import { describe, expect, it } from "vitest";
import { renderInline, renderMarkdown } from "./markdown";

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
