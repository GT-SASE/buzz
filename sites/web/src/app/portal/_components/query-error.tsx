"use client";

import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";

import { SoftButton } from "~/app/portal/_components/controls";
import { signInPath } from "~/app/portal/_lib/paths";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { cn } from "~/lib/utils";
import { errorText, isRetryable, isUnauthenticated } from "~/rpc/errors";

/** The part of a `useQuery` result this reads, so a caller passes the query itself. */
type FailedQuery = {
  error: unknown;
  isFetching: boolean;
  refetch: () => unknown;
};

/** The portal layout's `<main id="content" tabIndex={-1}>`. */
const MAIN_ID = "content";

/** Marks the root, so a ref callback on an action finds it again. */
const ROOT = "[data-query-error]";
const ACTION = "a[href], button";

/**
 * Ref callback for the root and for the block that holds the action. React 19
 * runs the function it returns when the node detaches, and it does so before
 * the node leaves the document, so `activeElement` still tells whether the
 * member was on Retry or Sign in. If so, once the commit has removed the node
 * and focus has dropped to <body>, focus goes
 * - to the action now in the root, or the root itself when the error has none,
 *   if the root is still on screen (the error changed under cached data), or
 * - to the page's main landmark if the root went too (the screen swapped it
 *   for its skeleton).
 * Focus that went elsewhere in between stays there. When root and action leave
 * together both cleanups run, but the first move takes focus off <body> and
 * the second sees that. Module level, so its identity is stable and the
 * cleanup runs only when the node unmounts. React 19 passes `null` only to a
 * ref that returns no cleanup, so that branch is the type's.
 */
function keepFocusInPage(node: HTMLElement | null) {
  if (node === null) return;
  return () => {
    if (!node.contains(document.activeElement)) return;
    const root = node.closest<HTMLElement>(ROOT);
    queueMicrotask(() => {
      const active = document.activeElement;
      if (active !== null && active !== document.body) return;
      if (root?.isConnected) {
        (root.querySelector<HTMLElement>(ACTION) ?? root).focus();
      } else {
        document.getElementById(MAIN_ID)?.focus();
      }
    });
  };
}

const actionClass =
  "ring-hairline text-navy hover:bg-cream h-auto min-h-11 rounded-md bg-transparent px-5 py-2.5 font-semibold ring-1";

/**
 * Sign-in that lands back on this page, query string included. Its own
 * component so the two location hooks run only when a session has ended.
 */
function SignInLink() {
  const pathname = usePathname();
  const search = useSearchParams().toString();
  const from = search === "" ? pathname : `${pathname}?${search}`;
  return (
    <SoftButton asChild variant="ghost" className={actionClass}>
      <Link href={signInPath(from)}>Sign in</Link>
    </SoftButton>
  );
}

/**
 * What a portal screen shows in place of its content when a query failed. The
 * sentence is announced as it appears (`role="alert"`). A Retry button asks the
 * query again. A call refused for want of a session links to sign-in instead,
 * and one a second try cannot change (not found, not allowed, bad input) shows
 * the sentence alone.
 *
 * When the first load failed the query has no data, so Retry puts it back to
 * pending and the screen swaps this component for its skeleton, and a refetch
 * on reconnect or window focus does the same without a click. The button the
 * member was on is then gone and focus would drop to <body>. Whatever removes
 * this while focus is inside it, focus moves to the page's main landmark
 * (`#content`, which the portal layout renders with `tabIndex={-1}`), and stays
 * where it is when the page has none or focus was elsewhere. When cached data
 * keeps this on screen but a new error swaps Retry for Sign in or back,
 * focus moves to the control that replaced it, or to this block when the error
 * now has none. Pressing Retry moves nothing: held with `aria-disabled` while
 * fetching, the button keeps focus and its "Retrying..." label is read.
 *
 * By default the sentence is bare red text and `className` goes on the wrapper
 * that carries the screen's layout. `variant="card"` is the destructive Alert
 * instead, with an optional `title`. The action sits outside the Alert, so the
 * label turning to "Retrying..." is not read out again as part of the alert.
 */
export function QueryError({
  query,
  variant = "text",
  title,
  className,
}: {
  query: FailedQuery;
  variant?: "text" | "card";
  title?: string;
  className?: string;
}) {
  const message = errorText(query.error);
  const kind = isUnauthenticated(query.error)
    ? "sign-in"
    : isRetryable(query.error)
      ? "retry"
      : null;
  // Keyed by kind: when the error changes from one to the other under cached
  // data this root stays, the block remounts, and its ref cleanup moves focus
  // from the control that went to the one that replaced it.
  const action = kind !== null && (
    <div key={kind} ref={keepFocusInPage} className="mt-3">
      {kind === "sign-in" ? (
        <SignInLink />
      ) : (
        <SoftButton
          type="button"
          variant="ghost"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
          className={actionClass}
        >
          {query.isFetching ? "Retrying..." : "Retry"}
        </SoftButton>
      )}
    </div>
  );

  if (variant === "card") {
    return (
      <div
        ref={keepFocusInPage}
        data-query-error=""
        tabIndex={-1}
        className="focus:outline-none"
      >
        <Alert variant="destructive" className={className}>
          {title !== undefined && <AlertTitle>{title}</AlertTitle>}
          <AlertDescription>
            <p>{message}</p>
          </AlertDescription>
        </Alert>
        {action}
      </div>
    );
  }

  return (
    <div
      ref={keepFocusInPage}
      data-query-error=""
      tabIndex={-1}
      className={cn("focus:outline-none", className)}
    >
      <p role="alert" className="text-destructive">
        {message}
      </p>
      {action}
    </div>
  );
}
