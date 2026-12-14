/** Primary navigation and the title shown in the top bar below 1024px. */
export interface NavItem {
  href: string;
  label: string;
}

export const NAV_ITEMS: NavItem[] = [
  { href: "/inbox", label: "Inbox" },
  { href: "/automations", label: "Automations" },
  { href: "/agents", label: "Agents" },
];

const TITLES: [prefix: string, title: string][] = [
  ["/admin", "Administration"],
  ["/inbox", "Inbox"],
  ["/automations", "Automations"],
  ["/agents/new", "New agent"],
  ["/teams/new", "New team"],
  ["/agents", "Agents"],
  ["/profile", "Profile"],
  ["/share", "Shared chat"],
];

/** Title for the phone/tablet top bar; the home and chat screens show the app name. */
export function pageTitle(pathname: string, appName: string): string {
  const hit = TITLES.find(
    ([p]) => pathname === p || pathname.startsWith(p + "/"),
  );
  return hit ? hit[1] : appName;
}

export function isActive(pathname: string, href: string): boolean {
  return pathname === href || pathname.startsWith(href + "/");
}
