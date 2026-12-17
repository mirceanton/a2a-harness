/**
 * Whether the current page's large PageHeader title is on screen. The
 * phone/tablet top bar hides its own copy of the title while it is, and
 * fades it in once the heading scrolls away (the "large title" pattern), so
 * the page name is never shown twice.
 */
export const pageTitle = $state({ onScreen: false });

/** Svelte action for the PageHeader <h1>. */
export function trackPageTitle(node: HTMLElement) {
  if (typeof IntersectionObserver === "undefined") return;
  // Hand the title to the top bar once the heading is mostly scrolled away.
  const observer = new IntersectionObserver(
    ([entry]) => {
      pageTitle.onScreen = entry.intersectionRatio >= 0.5;
    },
    { threshold: [0, 0.5, 1] },
  );
  observer.observe(node);
  return {
    destroy() {
      observer.disconnect();
      pageTitle.onScreen = false;
    },
  };
}
