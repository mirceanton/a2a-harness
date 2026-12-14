import { describe, expect, it } from "vitest";
import {
  pickGreeting,
  pickGreetingTemplate,
  renderGreeting,
} from "#lib/chat/greeting.ts";

describe("pickGreetingTemplate", () => {
  it("returns a template with {{name}} placeholder", () => {
    for (let i = 0; i < 20; i++) {
      const t = pickGreetingTemplate();
      expect(t).toContain("{{name}}");
    }
  });

  it("returns varied templates", () => {
    const results = new Set<string>();
    for (let i = 0; i < 100; i++) {
      results.add(pickGreetingTemplate());
    }
    expect(results.size).toBeGreaterThan(1);
  });

  it("filters by time of day (morning, hour 7)", () => {
    const results = new Set<string>();
    for (let i = 0; i < 50; i++) {
      results.add(pickGreetingTemplate(7));
    }
    const hasMorning = [...results].some(
      (t) =>
        t.includes("Rise") ||
        t.includes("coffee") ||
        t.includes("Good morning"),
    );
    expect(hasMorning).toBe(true);
  });

  it("filters by time of day (evening, hour 19)", () => {
    const results = new Set<string>();
    for (let i = 0; i < 50; i++) {
      results.add(pickGreetingTemplate(19));
    }
    const hasEvening = [...results].some((t) => t.includes("midnight oil"));
    expect(hasEvening).toBe(true);
  });

  it("filters by time of day (night, hour 3)", () => {
    const results = new Set<string>();
    for (let i = 0; i < 50; i++) {
      results.add(pickGreetingTemplate(3));
    }
    const hasNight = [...results].some((t) => t.includes("quiet"));
    expect(hasNight).toBe(true);
  });
});

describe("renderGreeting", () => {
  it("replaces {{name}} with ', Name' when name is present", () => {
    expect(renderGreeting("Hello{{name}}!", "Alice")).toBe("Hello, Alice!");
    expect(renderGreeting("Hey{{name}}, ready?", "Bob")).toBe(
      "Hey, Bob, ready?",
    );
  });

  it("removes {{name}} entirely when name is empty", () => {
    expect(renderGreeting("Hello{{name}}!", "")).toBe("Hello!");
    expect(renderGreeting("Hey{{name}}, ready?", "")).toBe("Hey, ready?");
  });

  it("produces grammatical output with empty name", () => {
    for (let i = 0; i < 30; i++) {
      const g = renderGreeting(pickGreetingTemplate(), "");
      // No hanging commas
      expect(g).not.toMatch(/,\s*$/);
      // No double spaces
      expect(g).not.toContain("  ");
      // No ", ?" or ",!" patterns
      expect(g).not.toMatch(/,\s*\?/);
      expect(g).not.toMatch(/,\s*!/);
    }
  });

  it("produces grammatical output with a name", () => {
    for (let i = 0; i < 30; i++) {
      const g = renderGreeting(pickGreetingTemplate(), "Test");
      expect(g).toContain("Test");
    }
  });
});

describe("pickGreeting (convenience)", () => {
  it("renders with name", () => {
    const g = pickGreeting("Zoe");
    expect(g).toContain("Zoe");
    expect(g).not.toContain("{{name}}");
  });

  it("renders without name and is grammatical", () => {
    const g = pickGreeting("");
    expect(g).not.toContain("{{name}}");
    expect(g).not.toMatch(/,\s*$/);
    expect(g).not.toContain("  ");
  });

  it("is time-of-day filtered", () => {
    const results = new Set<string>();
    for (let i = 0; i < 50; i++) {
      results.add(pickGreeting("X", 7));
    }
    const hasMorning = [...results].some(
      (g) =>
        g.includes("Rise") || g.includes("coffee") || g.includes("morning"),
    );
    expect(hasMorning).toBe(true);
  });
});
