"use client";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { useQuery } from "@connectrpc/connect-query";
import Link from "next/link";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { ruledList } from "~/app/portal/_components/styles";
import { formatDate } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
import { Skeleton } from "~/components/ui/skeleton";
import { isRefused } from "~/rpc/errors";
import { toPageList } from "~/rpc/page";

export function PageList() {
  const pages = useQuery(PageService.method.list, {}, { select: toPageList });

  if (pages.isPending) {
    return (
      <div aria-hidden="true" className={ruledList}>
        {[0, 1, 2, 3].map((row) => (
          <div key={row} className="py-4">
            <Skeleton className="h-5 w-64 max-w-full rounded" />
          </div>
        ))}
      </div>
    );
  }
  if (pages.data === undefined || isRefused(pages.error)) {
    return <QueryError query={pages} className="text-body-sm" />;
  }

  return (
    <div className="grid gap-6">
      {pages.data.length > 0 && (
        <div className="flex justify-end">
          <Action asChild tone="primary">
            <Link href="/portal/admin/pages/new">New page</Link>
          </Action>
        </div>
      )}
      {pages.data.length === 0 ? (
        <EmptyState headingLevel="h2" title="No pages yet">
          <Action asChild tone="primary">
            <Link href="/portal/admin/pages/new">New page</Link>
          </Action>
        </EmptyState>
      ) : (
        <ul role="list" className={ruledList}>
          {pages.data.map((page) => (
            <li key={page.id}>
              <Link
                href={`/portal/admin/pages/${page.id}`}
                className="hover:bg-cream flex flex-wrap items-center gap-x-4 gap-y-1 py-4"
              >
                <span className="text-navy-deep text-body font-extrabold">
                  {page.title}
                </span>
                <span className="text-ink-muted text-body-sm">
                  /{page.slug}
                </span>
                <Badge
                  variant={page.published ? "default" : "secondary"}
                  className="ml-auto"
                >
                  {!page.published
                    ? "Draft"
                    : page.hasDraft
                      ? "Published, unpublished changes"
                      : "Published"}
                </Badge>
                <span className="text-ink-muted text-body-sm tabular-nums">
                  Updated {formatDate(page.updatedAt)}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
