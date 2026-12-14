/**
 * Quirky, time-of-day-aware greetings for the new-chat page.
 * The template is picked randomly once per page visit;
 * the name is slotted in later when the profile resolves.
 * All templates are grammatical with or without a name.
 *
 * Usage:
 *   import { pickGreetingTemplate, renderGreeting } from "./greeting.ts";
 *   const tmpl = pickGreetingTemplate();          // once at init
 *   const text = renderGreeting(tmpl, "Alice");   // after profile loads
 */

/** Night: 00:00–05:59, Morning: 06:00–11:59, Afternoon: 12:00–16:59, Evening: 17:00–23:59 */
function timeOfDay(
  hour: number,
): "night" | "morning" | "afternoon" | "evening" {
  if (hour < 6) return "night";
  if (hour < 12) return "morning";
  if (hour < 17) return "afternoon";
  return "evening";
}

interface Greeting {
  /** Text template. Use {{name}} as placeholder; it is replaced with the name
   *  (preceded by a comma+space) when a name is present, or removed entirely. */
  text: string;
  /** If set, only eligible during this time of day. */
  tod?: "night" | "morning" | "afternoon" | "evening";
}

const GREETINGS: Greeting[] = [
  // Always-eligible greetings
  { text: "How can I help{{name}}?" },
  { text: "Hey{{name}}, what can I do for you?" },
  { text: "Hi{{name}}, ready when you are" },
  { text: "Hello{{name}}, let's make something happen" },
  { text: "What's the plan{{name}}?" },
  { text: "How can I assist{{name}}?" },
  { text: "Alright{{name}}, what are we working on?" },
  { text: "Welcome back{{name}}" },
  { text: "At your service{{name}}" },

  // Morning
  { text: "Rise and shine{{name}}!", tod: "morning" },
  { text: "Morning{{name}} — coffee first, then work", tod: "morning" },
  { text: "Good morning{{name}}! What's first?", tod: "morning" },

  // Afternoon
  { text: "Good afternoon{{name}}. Still going strong?", tod: "afternoon" },
  { text: "Afternoon{{name}} — power through", tod: "afternoon" },

  // Evening
  { text: "Good evening{{name}}. Burning the midnight oil?", tod: "evening" },
  { text: "Evening{{name}} — one last thing?", tod: "evening" },

  // Night
  { text: "Late night{{name}} — the quiet hours", tod: "night" },
  { text: "Burning the midnight oil{{name}}?", tod: "night" },
];

/**
 * Pick a greeting template randomly, filtered by time of day.
 * Called once per page visit; the result is stable thereafter.
 * The template contains `{{name}}` as a placeholder.
 *
 * @param hour  Current hour for time-of-day filtering (defaults to now).
 */
export function pickGreetingTemplate(hour?: number): string {
  const tod = timeOfDay(hour ?? new Date().getHours());
  const eligible = GREETINGS.filter((g) => !g.tod || g.tod === tod);
  const index = Math.floor(Math.random() * eligible.length);
  return eligible[index].text;
}

/**
 * Render a greeting template with the given name.
 * Replaces `{{name}}` with `, <name>` when name is non-empty, or removes it entirely.
 */
export function renderGreeting(template: string, name: string): string {
  return template.replace("{{name}}", name ? `, ${name}` : "");
}

/**
 * Convenience: pick a template and render it immediately.
 * Useful for testing and when the name is known up front.
 */
export function pickGreeting(name: string, hour?: number): string {
  return renderGreeting(pickGreetingTemplate(hour), name);
}
