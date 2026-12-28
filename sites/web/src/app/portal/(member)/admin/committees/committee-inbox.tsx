"use client";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { statusLabel } from "~/app/portal/_lib/committee-status";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import { formatCsvTime, formatDate } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { committees, selectedCommitteeIds } from "~/data/committees";
import { cn } from "~/lib/utils";
import { errorText, isRefused } from "~/rpc/errors";
import {
  toApplicationRows,
  toExport,
  type ApplicationRow,
} from "~/rpc/committee";

type Row = ApplicationRow;

function committeePhrase(row: {
  wantsEvents: boolean;
  wantsMarketing: boolean;
  wantsTreasury: boolean;
  wantsWebsite: boolean;
}) {
  const titles = selectedCommitteeIds(row).map(
    (id) => committees.find((committee) => committee.id === id)?.title ?? id,
  );
  return titles.join(", ");
}

function StatusBadge({ status }: { status: Row["status"] }) {
  return (
    <Badge
      variant={
        status === "accepted"
          ? "default"
          : status === "declined"
            ? "destructive"
            : "secondary"
      }
      className="font-semibold capitalize"
    >
      {statusLabel[status]}
    </Badge>
  );
}

export function CommitteeInbox({ cycle }: { cycle: string }) {
  const listing = useQuery(
    CommitteeService.method.list,
    { cycle },
    { select: toApplicationRows },
  );
  const [exporting, setExporting] = useState(false);
  const [exportStatus, setExportStatus] = useState("");
  const exportRows = useMutation(CommitteeService.method.exportCycle);

  if (listing.isPending) {
    return (
      <div className={ruledList}>
        {[0, 1, 2].map((row) => (
          <div key={row} className="py-3">
            <Skeleton className="h-4 w-40 rounded" />
            <Skeleton className="mt-2 h-3 w-56 max-w-full rounded" />
          </div>
        ))}
      </div>
    );
  }

  if (listing.data === undefined || isRefused(listing.error)) {
    return <QueryError query={listing} variant="card" />;
  }

  const rows = listing.data ?? [];

  const exportCycle = async () => {
    setExporting(true);
    setExportStatus("Preparing the export...");
    try {
      const { rows: exported, truncated } = toExport(
        await exportRows.mutateAsync({ cycle }),
      );

      downloadCsv(
        `sase-committee-applications-${cycle}.csv`,
        toCsv([
          [
            "Name",
            "Email",
            "Discord",
            "Committees",
            "Events why",
            "Events collabs",
            "Marketing why",
            "Marketing connections",
            "Treasury why",
            "Website why",
            "Website links",
            "Other orgs",
            "Comments",
            "Status",
            "Officer notes",
            "Submitted (Atlanta time)",
          ],
          ...exported.map((row) => [
            row.name ?? "",
            row.email,
            row.discordHandle,
            committeePhrase(row),
            row.eventsWhy ?? "",
            row.eventsCollabs ?? "",
            row.marketingWhy ?? "",
            row.marketingConnections ?? "",
            row.treasuryWhy ?? "",
            row.websiteWhy ?? "",
            row.websiteLinks ?? "",
            row.otherOrgs ?? "",
            row.comments ?? "",
            row.status,
            row.officerNotes ?? "",
            formatCsvTime(row.submittedAt),
          ]),
        ]),
      );

      setExportStatus(
        truncated
          ? `Exported the first ${exported.length} applications.`
          : `Exported ${exported.length} application${exported.length === 1 ? "" : "s"}.`,
      );
    } catch (error) {
      toast.error(
        error instanceof Error ? errorText(error) : "Could not export.",
      );
      setExportStatus("");
    } finally {
      setExporting(false);
    }
  };

  return (
    <>
      <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
        <h2 className={sectionTitle}>
          {rows.length} application{rows.length === 1 ? "" : "s"}
        </h2>
        <Action
          tone="quiet"
          disabled={exporting}
          onClick={() => void exportCycle()}
        >
          {exporting ? "Exporting..." : "Export CSV"}
        </Action>
      </div>
      {exportStatus && (
        <p className="text-ink-muted text-body-sm mb-4">{exportStatus}</p>
      )}

      {rows.length === 0 ? (
        <EmptyState title="No applications yet" />
      ) : (
        <>
          <ul className={cn(ruledList, "md:hidden")}>
            {rows.map((row) => (
              <li key={row.id}>
                <Link
                  href={`/portal/admin/committees/${row.id}`}
                  className="hover:bg-cream block py-3"
                >
                  <div className="flex items-start justify-between gap-3">
                    <p className="text-navy-deep min-w-0 font-extrabold break-words">
                      {row.name ?? row.email}
                    </p>
                    <StatusBadge status={row.status} />
                  </div>
                  {/* Its own line: beside the pill an email breaks mid-word. */}
                  <p className="text-ink-muted text-sm wrap-anywhere">
                    {row.email}
                  </p>
                  <p className="text-ink-muted mt-1 text-sm">
                    {committeePhrase(row)}
                  </p>
                </Link>
              </li>
            ))}
          </ul>

          <div className="hidden md:block">
            <Table label="Committee applications">
              <TableCaption className="sr-only">
                Committee applications
              </TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>Applicant</TableHead>
                  <TableHead>Committees</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>Submitted</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((row) => (
                  <TableRow key={row.id}>
                    <TableCell className="py-4 whitespace-normal">
                      <Link
                        href={`/portal/admin/committees/${row.id}`}
                        className="text-navy-deep font-semibold hover:underline"
                      >
                        {row.name ?? row.email}
                      </Link>
                      <p className="text-ink-muted text-body-sm mt-0.5">
                        {row.email}
                      </p>
                      <p className="text-ink-muted text-body-sm mt-0.5">
                        {row.discordHandle}
                      </p>
                    </TableCell>
                    <TableCell className="text-navy-deep font-medium">
                      {committeePhrase(row)}
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={row.status} />
                    </TableCell>
                    <TableCell className="text-ink-muted text-body-sm">
                      {formatDate(row.submittedAt)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </>
      )}
    </>
  );
}
