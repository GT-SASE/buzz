"use client";

import { useCallback, useSyncExternalStore, type ReactNode } from "react";

/**
 * Committee recruiting on /join and /website-team. Both pages are prerendered
 * and refreshed hourly, so "applications close Friday at 5 pm" can sit in the
 * HTML for up to an hour after Friday at 5 pm. The server renders the open
 * notice only while the cycle is open and passes it in as `children`; this
 * gate hides it (and shows `closed`, if given) once the visitor's own clock
 * passes `closesAt`, including while the page is already open.
 *
 * The server and the hydration pass both answer "open", so the markup matches;
 * a visitor past the close time gets the closed view on the first client
 * render. React only: this file is client JS on those two pages.
 * tests/web/public-bundle.test.ts keeps other imports out.
 */

/** setTimeout keeps its delay in 32 bits and fires at once beyond this. */
const MAX_DELAY_MS = 2 ** 31 - 1;

const open = (closesAt: number) => Date.now() < closesAt;

const serverSnapshot = () => true;

export function RecruitingGate({
  closesAt,
  closed = null,
  children,
}: {
  /** The close instant, in epoch milliseconds. */
  closesAt: number;
  closed?: ReactNode;
  children: ReactNode;
}) {
  const subscribe = useCallback(
    (notify: () => void) => {
      let timer: ReturnType<typeof setTimeout> | undefined;
      const arm = () => {
        const left = closesAt - Date.now();
        if (left <= 0) return;
        timer = setTimeout(
          () => {
            notify();
            arm();
          },
          Math.min(left, MAX_DELAY_MS),
        );
      };
      arm();
      return () => clearTimeout(timer);
    },
    [closesAt],
  );
  const isOpen = useSyncExternalStore(
    subscribe,
    () => open(closesAt),
    serverSnapshot,
  );
  return isOpen ? children : closed;
}
