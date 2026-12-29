"use client";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText, isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { toVersions } from "~/rpc/page";

const stateLabel = {
  live: "Live",
  published: "Published earlier",
  draft: "Draft",
  replaced: "Replaced draft",
} as const;

export function PageHistory({
  pageId,
  unsaved = false,
}: {
  pageId: string;
  /** The editor holds text that a restore would replace. */
  unsaved?: boolean;
}) {
  const invalidate = useInvalidate();
  const versions = useQuery(
    PageService.method.versions,
    { id: pageId },
    { select: toVersions },
  );
  const restore = useMutation(PageService.method.restore, {
    onSuccess: async ({ number }) => {
      toast.success(
        `Restored as draft v${number}. Publish it to make it live.`,
      );
      await invalidate(
        PageService.method.versions,
        PageService.method.byId,
        PageService.method.list,
      );
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <section aria-label="Version history" className="grid gap-3">
      <h2 className={sectionTitle}>Version history</h2>
      {unsaved && (
        <p className="text-ink-muted text-body-sm">Save first to restore.</p>
      )}
      {versions.isPending ? (
        <Skeleton className="h-24 w-full rounded" />
      ) : versions.data === undefined || isRefused(versions.error) ? (
        <QueryError query={versions} className="text-body-sm" />
      ) : versions.data.length === 0 ? (
        <p className="text-ink-muted text-body-sm">No versions yet.</p>
      ) : (
        <ul role="list" className={ruledList}>
          {versions.data.map((version) => (
            <li
              key={version.number}
              className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3"
            >
              <span className="text-navy-deep text-body font-semibold tabular-nums">
                v{version.number}
              </span>
              <span className="text-body-sm min-w-0 flex-1">
                {version.title}
                <span className="text-ink-muted"> /{version.slug}</span>
                {version.restoredFrom !== null && (
                  <span className="text-ink-muted">
                    {" "}
                    restored from v{version.restoredFrom}
                  </span>
                )}
              </span>
              <Badge
                variant={version.state === "live" ? "default" : "secondary"}
              >
                {stateLabel[version.state]}
              </Badge>
              <span className="text-ink-muted text-body-sm">
                {formatEventTime(version.publishedAt ?? version.updatedAt)}
                {(version.authorName ?? version.authorEmail) &&
                  `, ${version.authorName ?? version.authorEmail}`}
              </span>
              {version.state !== "draft" && (
                <ConfirmDialog
                  title={`Restore v${version.number}?`}
                  body="It becomes a new draft; the live page changes when you publish. Your open draft stays in the history."
                  action="Restore as draft"
                  onConfirm={() =>
                    restore.mutate({ id: pageId, number: version.number })
                  }
                >
                  <Action disabled={restore.isPending || unsaved}>
                    Restore
                  </Action>
                </ConfirmDialog>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
