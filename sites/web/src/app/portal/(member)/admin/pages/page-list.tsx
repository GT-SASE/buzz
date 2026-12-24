"use client";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { useQuery } from "@connectrpc/connect-query";
import Link from "next/link";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { formatDate } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
import { Skeleton } from "~/components/ui/skeleton";
import { toPageList } from "~/rpc/page";

export function PageList() {
  const pages = useQuery(PageService.method.list, {}, { select: toPageList });

  if (pages.isPending) return <Skeleton className="h-40 w-full" />;
  if (pages.isError) {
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
        <EmptyState
          headingLevel="h2"
          title="No pages yet."
          body="Create one to publish something on the public site without a code change."
        >
          <Action asChild tone="primary">
            <Link href="/portal/admin/pages/new">New page</Link>
          </Action>
        </EmptyState>
      ) : (
        <ul role="list" className="border-navy-deep border-t-2">
          {pages.data.map((page) => (
            <li key={page.id} className="border-navy-deep border-b-2">
              <Link
                href={`/portal/admin/pages/${page.id}`}
                className="hover:bg-dino-pale flex flex-wrap items-center gap-x-4 gap-y-1 px-2 py-4 transition"
              >
                <span className="text-navy-deep text-body font-semibold">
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
