"use client";

import { useEffect } from "react";

// Every dirty form listens, and only the first one a click reaches asks.
const asked = new WeakSet<Event>();
// When the officer last agreed to leave. A link that loads a whole page, as one
// in the Markdown preview does, would otherwise have the browser ask again.
let agreedAt = 0;

/** A plain click on a link that takes this tab to another page of the site. */
function leavesPage(event: MouseEvent): boolean {
  const modified =
    event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
  if (event.button !== 0 || modified) return false;
  const link =
    event.target instanceof Element ? event.target.closest("a[href]") : null;
  return (
    link instanceof HTMLAnchorElement &&
    link.target !== "_blank" &&
    !link.hasAttribute("download") &&
    link.origin === window.location.origin &&
    link.pathname !== window.location.pathname
  );
}

/**
 * While `dirty`, asks before typed text is lost: the browser's own prompt when
 * the tab is closed or reloaded, and a question when a link leads to another
 * page. The Back button is not covered.
 */
export function useWarnBeforeLeaving(dirty: boolean) {
  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => {
      if (Date.now() - agreedAt > 1000) event.preventDefault();
    };
    // Capturing on the window runs before React's listeners, so a refused click
    // never reaches <Link>.
    const ask = (event: MouseEvent) => {
      if (asked.has(event) || !leavesPage(event)) return;
      asked.add(event);
      if (window.confirm("Leave without saving?")) {
        agreedAt = Date.now();
        return;
      }
      event.preventDefault();
      event.stopImmediatePropagation();
    };
    window.addEventListener("beforeunload", warn);
    window.addEventListener("click", ask, true);
    return () => {
      window.removeEventListener("beforeunload", warn);
      window.removeEventListener("click", ask, true);
    };
  }, [dirty]);
}
