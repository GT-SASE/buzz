import { pageTitle } from "~/app/portal/_components/styles";
import { cn } from "~/lib/utils";

/** The one heading of a portal page, with the page's actions beside it. */
export function PageTitle({
  title,
  aside,
}: {
  title: string;
  aside?: React.ReactNode;
}) {
  return (
    <header
      className={cn(
        "grid gap-4",
        !!aside && "sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center sm:gap-6",
      )}
    >
      <h1 className={pageTitle}>{title}</h1>
      {aside}
    </header>
  );
}
