import { describe, expect, it } from "vitest";
import { describeCron, scheduleLabel } from "./schedule";
import {
  formatDate,
  formatDateTime,
  formatRelative,
  formatTime,
  toDate,
} from "./time";

// Local-time construction keeps these independent of the runner's zone.
const now = new Date(2026, 11, 17, 19, 30);
const at = (y: number, m: number, d: number, h = 9, min = 14) =>
  new Date(y, m, d, h, min);

describe("time formatting", () => {
  it("accepts protobuf timestamps, dates and epoch ms", () => {
    const d = at(2026, 11, 17);
    const seconds = BigInt(Math.floor(d.getTime() / 1000));
    expect(toDate({ seconds }).getTime()).toBe(d.getTime());
    expect(toDate(d.getTime()).getTime()).toBe(d.getTime());
  });

  it("names today and yesterday, then the calendar date", () => {
    expect(formatDate(at(2026, 11, 17), now)).toBe("Today");
    expect(formatDate(at(2026, 11, 16), now)).toBe("Yesterday");
    const dec14 = at(2026, 11, 14);
    expect(formatDate(dec14, now)).toBe(
      dec14.toLocaleDateString(undefined, { month: "short", day: "numeric" }),
    );
  });

  it("adds the year only for other years", () => {
    const old = at(2025, 11, 14);
    expect(formatDate(old, now)).toBe(
      old.toLocaleDateString(undefined, {
        month: "short",
        day: "numeric",
        year: "numeric",
      }),
    );
    expect(formatDateTime(old, now)).toBe(formatDate(old, now));
  });

  it("joins day and time", () => {
    const d = at(2026, 11, 16, 8, 0);
    expect(formatDateTime(d, now)).toBe(`Yesterday, ${formatTime(d)}`);
  });

  it("is relative within a week", () => {
    expect(formatRelative(new Date(now.getTime() - 20_000), now)).toBe(
      "just now",
    );
    const rtf = new Intl.RelativeTimeFormat(undefined, {
      numeric: "auto",
      style: "short",
    });
    expect(formatRelative(new Date(now.getTime() - 5 * 60_000), now)).toBe(
      rtf.format(-5, "minute"),
    );
    expect(formatRelative(new Date(now.getTime() - 3 * 3_600_000), now)).toBe(
      rtf.format(-3, "hour"),
    );
    const old = at(2026, 10, 2);
    expect(formatRelative(old, now)).toBe(formatDate(old, now));
  });
});

describe("describeCron", () => {
  it.each([
    ["0 6 * * *", "Every day at 06:00"],
    ["30 9 * * 1-5", "Weekdays at 09:30"],
    ["0 10 * * 0,6", "Weekends at 10:00"],
    ["0 8 * * 1", "Every Monday at 08:00"],
    ["0 8 * * 1,3", "Every Monday and Wednesday at 08:00"],
    ["0 8 * * 7", "Every Sunday at 08:00"],
    ["0 3 1 * *", "Monthly on the 1st at 03:00"],
    ["0 3 22 * *", "Monthly on the 22nd at 03:00"],
    ["*/15 * * * *", "Every 15 minutes"],
    ["* * * * *", "Every minute"],
    ["5 * * * *", "Every hour at :05"],
    ["0 */6 * * *", "Every 6 hours"],
    ["15 */2 * * *", "Every 2 hours at :15"],
  ])("%s → %s", (cron, text) => {
    expect(describeCron(cron)).toBe(text);
  });

  it("returns null for shapes it does not cover", () => {
    expect(describeCron("0 6 * 1 *")).toBeNull();
    expect(describeCron("0 6-8 * * *")).toBeNull();
    expect(describeCron("0 6 * *")).toBeNull();
  });

  it("falls back to the expression", () => {
    expect(scheduleLabel(" 0 6-8 * * * ")).toBe("Cron: 0 6-8 * * *");
  });
});
