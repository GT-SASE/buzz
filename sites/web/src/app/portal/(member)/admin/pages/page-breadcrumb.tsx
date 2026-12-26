import Link from "next/link";

import { Action } from "~/app/portal/_components/controls";
import { PageTitle } from "~/app/portal/_components/page-title";

/** The editor's title, with the way back to the list. */
export function PageBreadcrumb({ current }: { current: string }) {
  return (
    <div className="mb-6">
      <PageTitle
        title={current}
        aside={
          <Action asChild>
            <Link href="/portal/admin/pages">All pages</Link>
          </Action>
        }
      />
    </div>
  );
}
