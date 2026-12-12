"use client";

import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";

import { SoftButton } from "~/app/portal/_components/controls";
import { signInPath } from "~/app/portal/_lib/paths";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { errorText, isRetryable, isUnauthenticated } from "~/rpc/errors";

/** The part of a `useQuery` result this reads, so a caller passes the query itself. */
type FailedQuery = {
  error: unknown;
  isFetching: boolean;
  refetch: () => unknown;
};

/** The portal layout's `<main id="content" tabIndex={-1}>`. */
const MAIN_ID = "content";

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
 * pending and the screen swaps this component for its skeleton: the button the
 * member pressed is gone, and focus would drop to <body>. Retry therefore moves
 * focus to the page's main landmark (`#content`, which the portal layout
 * renders with `tabIndex={-1}`), and leaves it where it is when the page has
 * none. Held with `aria-disabled` while fetching, the button keeps focus when
 * cached data keeps this on screen.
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
  const action = isUnauthenticated(query.error) ? (
    <SignInLink />
  ) : isRetryable(query.error) ? (
    <SoftButton
      type="button"
      variant="ghost"
      disabled={query.isFetching}
      onClick={() => {
        void query.refetch();
        document.getElementById(MAIN_ID)?.focus();
      }}
      className={actionClass}
    >
      {query.isFetching ? "Retrying..." : "Retry"}
    </SoftButton>
  ) : null;

  if (variant === "card") {
    return (
      <div>
        <Alert variant="destructive" className={className}>
          {title !== undefined && <AlertTitle>{title}</AlertTitle>}
          <AlertDescription>
            <p>{message}</p>
          </AlertDescription>
        </Alert>
        {action && <div className="mt-3">{action}</div>}
      </div>
    );
  }

  return (
    <div className={className}>
      <p role="alert" className="text-destructive">
        {message}
      </p>
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}
