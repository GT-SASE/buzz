import { PageTitle } from "~/app/portal/_components/page-title";
import { emptyPanel, sectionTitle } from "~/app/portal/_components/styles";
import { SaseDino } from "~/components/site";
import { cn } from "~/lib/utils";

/** Portal masthead. Quieter than the marketing `PageHeader` on purpose. */
export function PortalHeader({
  title,
  body,
  aside,
}: {
  title: string;
  body?: string;
  aside?: React.ReactNode;
}) {
  return (
    <section className="px-5 pt-5 sm:px-6 sm:pt-8">
      <div className="max-w-content mx-auto">
        <PageTitle title={title} body={body} aside={aside} />
      </div>
    </section>
  );
}

/** Nothing here yet, with the action that fills it. */
export function EmptyState({
  title,
  body,
  children,
  headingLevel: Heading = "h3",
}: {
  title: string;
  body?: string;
  children?: React.ReactNode;
  /** Pass "h2" where no h2 comes before it, so levels do not skip. */
  headingLevel?: "h2" | "h3";
}) {
  return (
    <div className={emptyPanel}>
      <SaseDino className="mx-auto mb-4 h-16" />
      <Heading className={cn(sectionTitle, "text-balance")}>{title}</Heading>
      {body && (
        <p className="text-ink-muted text-body max-w-measure mx-auto mt-3">
          {body}
        </p>
      )}
      {children && (
        <div className="mt-6 flex flex-wrap justify-center gap-3">
          {children}
        </div>
      )}
    </div>
  );
}

export { SignOutButton } from "./sign-out-button";
