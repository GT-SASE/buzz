import {
  kicker as kickerClass,
  pageTitle,
} from "~/app/portal/_components/styles";
import { cn } from "~/lib/utils";

/** The one heading of a portal page, with the page's actions beside it. */
export function PageTitle({
  title,
  kicker,
  body,
  aside,
}: {
  title: string;
  kicker?: string;
  body?: React.ReactNode;
  aside?: React.ReactNode;
}) {
  return (
    <header
      className={cn(
        "grid gap-4",
        !!aside && "sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center sm:gap-6",
      )}
    >
      <div className="min-w-0">
        {!!kicker && <p className={cn(kickerClass, "mb-1.5")}>{kicker}</p>}
        <h1 className={pageTitle}>{title}</h1>
        {!!body && (
          <p className="text-ink-muted text-body-sm max-w-measure mt-2">
            {body}
          </p>
        )}
      </div>
      {aside}
    </header>
  );
}
