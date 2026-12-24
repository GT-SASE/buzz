import {
  kicker as kickerClass,
  pageTitle,
} from "~/app/portal/_components/styles";
import { cn } from "~/lib/utils";

/** The one heading of a portal page, closed by a heavy navy rule. */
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
        "border-navy-deep grid gap-4 border-b-[3px] pb-4 sm:pb-5",
        !!aside && "lg:grid-cols-[minmax(0,1fr)_auto] lg:items-end lg:gap-12",
      )}
    >
      <div className="@container min-w-0">
        {!!kicker && <p className={cn(kickerClass, "mb-1.5")}>{kicker}</p>}
        <h1 className={pageTitle}>{title}</h1>
        {!!body && (
          <p className="text-ink-muted text-body max-w-measure mt-2 sm:mt-3">
            {body}
          </p>
        )}
      </div>
      {aside}
    </header>
  );
}
