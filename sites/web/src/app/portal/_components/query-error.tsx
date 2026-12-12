"use client";

import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";

import { SoftButton } from "~/app/portal/_components/controls";
import { signInPath } from "~/app/portal/_lib/paths";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { errorText, isUnauthenticated } from "~/rpc/errors";

/** The part of a `useQuery` result this reads, so a caller passes the query itself. */
type FailedQuery = {
  error: unknown;
  isFetching: boolean;
  refetch: () => unknown;
};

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
 * query again, held with `aria-disabled` while it runs so it keeps focus. A call
 * refused for want of a session cannot be retried, so it links to sign-in
 * instead.
 *
 * By default the sentence is bare red text and `className` goes on the wrapper
 * that carries the screen's layout. `variant="card"` is the destructive Alert
 * instead, with an optional `title`; the Alert's own `role="alert"` announces
 * it.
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
  );

  if (variant === "card") {
    return (
      <Alert variant="destructive" className={className}>
        {title !== undefined && <AlertTitle>{title}</AlertTitle>}
        <AlertDescription>
          <p>{message}</p>
          <div className="mt-2">{action}</div>
        </AlertDescription>
      </Alert>
    );
  }

  return (
    <div className={className}>
      <p role="alert" className="text-destructive">
        {message}
      </p>
      <div className="mt-3">{action}</div>
    </div>
  );
}
