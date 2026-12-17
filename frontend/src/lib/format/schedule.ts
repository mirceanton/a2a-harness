/**
 * Plain-language wording for five-field cron expressions, for lists and
 * details where people scan schedules ("Every day at 06:00"). Covers the
 * shapes people actually write; anything else returns null so the caller
 * can fall back to showing the expression itself.
 */

const WEEKDAYS = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

const isNum = (s: string) => /^\d+$/.test(s);
const pad = (n: string) => n.padStart(2, "0");

function weekdays(field: string): string | null {
  if (field === "1-5") return "weekdays";
  if (field === "0,6" || field === "6,0") return "weekends";
  const days = field.split(",");
  if (!days.every((d) => isNum(d) && Number(d) <= 7)) return null;
  const names = days.map((d) => WEEKDAYS[Number(d) % 7]);
  if (names.length === 1) return names[0];
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

function ordinal(n: number): string {
  const s = ["th", "st", "nd", "rd"];
  const v = n % 100;
  return n + (s[(v - 20) % 10] || s[v] || s[0]);
}

/**
 * "Every day at 06:00", "Weekdays at 09:30", "Every Monday at 08:00",
 * "Monthly on the 1st at 03:00", "Every 15 minutes", "Every hour at :05",
 * "Every 6 hours"; null when the expression is not one of these shapes.
 */
export function describeCron(expression: string): string | null {
  const f = expression.trim().split(/\s+/);
  if (f.length !== 5) return null;
  const [min, hour, dom, mon, dow] = f;
  if (mon !== "*") return null;

  // Every N minutes / every minute
  if (hour === "*" && dom === "*" && dow === "*") {
    if (min === "*") return "Every minute";
    const step = /^\*\/(\d+)$/.exec(min);
    if (step) return `Every ${step[1]} minutes`;
    if (isNum(min)) return `Every hour at :${pad(min)}`;
    return null;
  }

  // Every N hours
  const hourStep = /^\*\/(\d+)$/.exec(hour);
  if (hourStep && isNum(min) && dom === "*" && dow === "*") {
    const at = min === "0" ? "" : ` at :${pad(min)}`;
    return `Every ${hourStep[1]} hours${at}`;
  }

  if (!isNum(min) || !isNum(hour)) return null;
  const time = `${pad(hour)}:${pad(min)}`;

  if (dom === "*" && dow === "*") return `Every day at ${time}`;
  if (dom === "*") {
    const days = weekdays(dow);
    if (!days) return null;
    if (days === "weekdays" || days === "weekends")
      return `${days[0].toUpperCase()}${days.slice(1)} at ${time}`;
    return `Every ${days} at ${time}`;
  }
  if (dow === "*" && isNum(dom))
    return `Monthly on the ${ordinal(Number(dom))} at ${time}`;
  return null;
}

/** describeCron, falling back to "Cron: <expression>". */
export function scheduleLabel(expression: string): string {
  return describeCron(expression) ?? `Cron: ${expression.trim()}`;
}
