/** Primary navigation and the title shown in the top bar below 1024px. */
export interface NavItem {
  href: string;
  label: string;
  icon?: "chat" | "inbox" | "clock" | "agents";
}

export const NAV_ITEMS: NavItem[] = [
  { href: "/chats", label: "All chats", icon: "chat" },
  { href: "/inbox", label: "Inbox", icon: "inbox" },
  { href: "/automations", label: "Automations", icon: "clock" },
  { href: "/agents", label: "Agents", icon: "agents" },
];

const TITLES: [prefix: string, title: string][] = [
  ["/admin", "Administration"],
  ["/inbox", "Inbox"],
  ["/chats", "All chats"],
  ["/runs", "Run history"],
  ["/automations/new", "New automation"],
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

/** Runs belong to Automations in the sidebar, whichever scope they are viewed in. */
export function navActive(pathname: string, href: string): boolean {
  if (href === "/automations" && pathname.startsWith("/runs")) return true;
  return isActive(pathname, href);
}
