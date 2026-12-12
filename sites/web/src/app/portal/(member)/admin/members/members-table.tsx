"use client";

import {
  callUnaryMethod,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import Link from "next/link";
import { useRef, useState } from "react";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { Action, Field, inputClass } from "~/app/portal/_components/controls";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { RoleBadge } from "~/app/portal/_components/role-badge";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import { formatDate } from "~/app/portal/_lib/format";
import { roleLabel } from "~/app/portal/_lib/roles";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Input } from "~/components/ui/input";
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
import { cn } from "~/lib/utils";
import { errorText } from "~/rpc/errors";
import {
  graduationYears,
  maybeInstant,
  roleName,
  roster,
  rosterSort,
  type RosterRow,
  type RosterSortKey,
} from "~/rpc/shapes-a";

type Member = RosterRow;
type SortKey = RosterSortKey;

const PAGE_SIZE = 25;
const DEBOUNCE_MS = 250;
/** Matches the router's input cap, so a long paste cannot become a zod error. */
const SEARCH_MAX = 100;

/**
 * Each sort has one fixed direction — a roster read "least recent first" is
 * nobody's question — so a header click picks a sort rather than flipping one.
 */
const sorts = {
  points: { direction: "descending", phrase: "highest first" },
  name: { direction: "ascending", phrase: "A to Z" },
  recent: { direction: "descending", phrase: "most recent first" },
} as const;

const columnHeading =
  "text-eyebrow tracking-caps text-ink-muted h-auto py-3 font-semibold uppercase";

function SortHeader({
  label,
  sortKey,
  sort,
  onSort,
  className,
}: {
  label: string;
  sortKey: SortKey;
  sort: SortKey;
  onSort: (next: SortKey) => void;
  className?: string;
}) {
  const active = sort === sortKey;
  const { direction, phrase } = sorts[sortKey];

  return (
    <TableHead
      aria-sort={active ? direction : "none"}
      className={cn(columnHeading, className)}
    >
      <button
        type="button"
        onClick={() => onSort(sortKey)}
        aria-label={
          active ? `${label}, sorted ${phrase}` : `Sort by ${label}, ${phrase}`
        }
        className={cn(
          "inline-flex min-h-11 items-center gap-1.5",
          active ? "text-navy" : "hover:text-navy",
        )}
      >
        {label}
        {/* Held in the layout when inactive so the heading does not jump, and
            so the arrow — not colour alone — marks the sorted column. */}
        <span aria-hidden="true" className={active ? "" : "opacity-0"}>
          {direction === "ascending" ? "↑" : "↓"}
        </span>
      </button>
    </TableHead>
  );
}

function RosterTable({
  sort,
  onSort,
  children,
}: {
  sort: SortKey;
  onSort: (next: SortKey) => void;
  children: React.ReactNode;
}) {
  return (
    <div className="border-hairline bg-paper/50 overflow-hidden rounded-xl border shadow-xs">
      <Table label="Members" className="min-w-[52rem] text-left">
        <TableCaption className="sr-only">Members</TableCaption>
        <TableHeader className="bg-cream/40 border-hairline border-b">
          <TableRow className="border-hairline">
            {/* w-full on the one elastic column; the rest hug their text. */}
            <SortHeader
              label="Name"
              sortKey="name"
              sort={sort}
              onSort={onSort}
              className="w-full pr-6 font-semibold"
            />
            <TableHead className={cn(columnHeading, "pr-6 font-semibold")}>
              Email
            </TableHead>
            <TableHead className={cn(columnHeading, "pr-6 font-semibold")}>
              Role
            </TableHead>
            <TableHead className={cn(columnHeading, "pr-6 font-semibold")}>
              Class of
            </TableHead>
            <SortHeader
              label="All-time points"
              sortKey="points"
              sort={sort}
              onSort={onSort}
              className="pr-6 text-right font-semibold"
            />
            <TableHead
              className={cn(columnHeading, "pr-6 text-right font-semibold")}
            >
              Events
            </TableHead>
            <SortHeader
              label="Last check-in"
              sortKey="recent"
              sort={sort}
              onSort={onSort}
              className="text-right font-semibold"
            />
          </TableRow>
        </TableHeader>
        <TableBody>{children}</TableBody>
      </Table>
    </div>
  );
}

function MemberCard({
  member,
  graduationYear,
}: {
  member: Member;
  graduationYear: number | undefined;
}) {
  return (
    <li>
      <Link
        href={`/portal/admin/members/${member.id}`}
        className="border-hairline bg-paper/80 hover:border-gold-ink/30 block min-h-11 rounded-xl border p-4 shadow-xs transition-colors"
      >
        <div className="flex items-start justify-between gap-3">
          <p className="font-display text-navy text-base font-bold">
            {member.name ?? "—"}
          </p>
          <RoleBadge role={member.role} className="shrink-0" />
        </div>
        <p className="text-ink-muted text-body-sm mt-1 break-all">
          {member.email}
        </p>
        <div className="border-hairline text-ink-muted text-body-sm mt-3 flex items-center justify-between border-t pt-2.5 tabular-nums">
          <span>
            {member.totalPoints} pts all time · {member.totalEvents}{" "}
            {member.totalEvents === 1 ? "event" : "events"}
            {graduationYear ? ` · Class of ${graduationYear}` : ""}
          </span>
          <span>
            Last:{" "}
            {member.lastCheckInAt ? formatDate(member.lastCheckInAt) : "never"}
          </span>
        </div>
      </Link>
    </li>
  );
}

function MemberRow({
  member,
  graduationYear,
}: {
  member: Member;
  graduationYear: number | undefined;
}) {
  return (
    <TableRow className="border-hairline hover:bg-cream/30 transition-colors">
      <TableCell className="py-3.5 pr-6 whitespace-normal">
        {/* A real anchor, so middle-click and open-in-new-tab work. The label
            carries the email when there is no name to read out. */}
        <Link
          href={`/portal/admin/members/${member.id}`}
          aria-label={member.name ?? `Member ${member.email}`}
          className="font-display text-navy hover:text-gold-ink inline-flex min-h-9 items-center text-base font-bold"
        >
          {member.name ?? "—"}
        </Link>
      </TableCell>

      <TableCell className="text-ink-muted text-body-sm py-3.5 pr-6">
        {member.email}
      </TableCell>

      <TableCell className="py-3.5 pr-6">
        <RoleBadge role={member.role} />
      </TableCell>

      <TableCell className="text-ink-muted text-body-sm py-3.5 pr-6 tabular-nums">
        {graduationYear ?? "—"}
      </TableCell>

      <TableCell className="text-navy py-3.5 pr-6 text-right font-bold tabular-nums">
        {member.totalPoints}
      </TableCell>

      <TableCell className="text-ink-muted py-3.5 pr-6 text-right tabular-nums">
        {member.totalEvents}
      </TableCell>

      <TableCell className="text-ink-muted text-body-sm py-3.5 text-right tabular-nums">
        {member.lastCheckInAt ? formatDate(member.lastCheckInAt) : "Never"}
      </TableCell>
    </TableRow>
  );
}

function SkeletonRows() {
  return (
    <>
      {Array.from({ length: 6 }, (_, index) => (
        <TableRow key={index} className="border-hairline">
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-4 w-40" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-3 w-52" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-5 w-16 rounded-full" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-4 w-10" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="ml-auto h-4 w-8" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="ml-auto h-4 w-8" />
          </TableCell>
          <TableCell className="py-4">
            <Skeleton className="ml-auto h-4 w-24" />
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

function exportFilename(term: string) {
  const slug = term.replace(/[^\w-]+/g, "-").replace(/^-+|-+$/g, "");
  return slug ? `chapter-roster-${slug}.csv` : "chapter-roster.csv";
}

export function MembersTable() {
  const [search, setSearch] = useState("");
  const [term, setTerm] = useState("");
  const [offset, setOffset] = useState(0);
  const [sort, setSort] = useState<SortKey>("points");
  const [exporting, setExporting] = useState(false);
  const [exportStatus, setExportStatus] = useState("");

  const transport = useTransport();

  const pending = useRef<number | undefined>(undefined);
  // The term the timer last handed to `term`, for the check below. Not `term`
  // itself: a keystroke that lands after the timer fired and before React
  // committed it runs against the render that still has the old term, and a
  // timer that compared against that would drop the update, leaving the box and
  // the query disagreeing.
  const applied = useRef("");

  // The query follows `term`, which trails `search` by a pause in typing. The
  // offset resets with the term, in the same commit: a page 3 left behind by a
  // narrower search renders as "no members found". Only on a real change, so a
  // typed-then-deleted character does not throw away the page. `applied` only
  // changes from this timer or from clearSearch.
  const typeSearch = (value: string) => {
    setSearch(value);
    window.clearTimeout(pending.current);
    pending.current = window.setTimeout(() => {
      const next = value.trim();
      if (next === applied.current) return;
      applied.current = next;
      setTerm(next);
      setOffset(0);
      setExportStatus("");
    }, DEBOUNCE_MS);
  };

  const listing = useQuery(
    MemberService.method.list,
    {
      search: term.length > 0 ? term : undefined,
      limit: PAGE_SIZE,
      offset,
      sort: rosterSort[sort],
    },
    // Paging swaps the query key; without this the rows drop to skeletons for
    // every click of Next.
    { select: roster, placeholderData: keepPreviousData },
  );

  const members = listing.data?.members ?? [];
  // Its own read, so a database that has not run the profile migration still
  // lists the roster; the column is then just empty.
  const years = useQuery(
    MemberService.method.graduationYears,
    { userIds: members.map((member) => member.id) },
    {
      select: graduationYears,
      enabled: members.length > 0,
      placeholderData: keepPreviousData,
    },
  ).data;
  const total = listing.data?.total ?? 0;
  const stale = listing.isPlaceholderData;

  // Clamped: `offset` moves in the click's commit while the placeholder rows
  // are still the previous page, so the unclamped end can read past the total —
  // and this string is what the live region announces.
  const countLine = listing.isPending
    ? "Loading members."
    : total === 0
      ? "No members found."
      : `Showing ${offset + 1}-${Math.min(offset + members.length, total)} of ${total} member${total === 1 ? "" : "s"}`;

  // The export result shares the live region with the count, so it is cleared
  // whenever the window moves — otherwise "Exported 412 members" is announced
  // again beside a count of the 3 that a later search matched.
  const clearSearch = () => {
    window.clearTimeout(pending.current);
    applied.current = "";
    setSearch("");
    setTerm("");
    setOffset(0);
    setExportStatus("");
  };

  // A sort is part of the query key, so it moves the window the same way a new
  // search does: page 3 of "by points" is not page 3 of "by name".
  const changeSort = (next: SortKey) => {
    if (next === sort) return;
    setSort(next);
    setOffset(0);
    setExportStatus("");
  };

  const goTo = (next: number) => {
    setOffset(next);
    setExportStatus("");
  };

  // The whole matching roster, fetched on the click rather than kept warm on
  // every render of the page.
  const exportRoster = async () => {
    setExporting(true);
    setExportStatus("Preparing the export...");

    try {
      // Called outside the query cache, or a second export would be answered
      // from it with the previous snapshot as fresh. It also writes an audit row.
      const { members: rows, truncated } = await callUnaryMethod(
        transport,
        MemberService.method.exportRoster,
        { search: term.length > 0 ? term : undefined },
      );

      downloadCsv(
        exportFilename(term),
        toCsv([
          ["Name", "Email", "Role", "Points", "Events", "Last check-in"],
          ...rows.map((row) => [
            row.name ?? "",
            row.email,
            roleLabel(roleName(row.role)),
            row.totalPoints,
            row.totalEvents,
            maybeInstant(row.lastCheckInAt)?.toISOString() ?? "",
          ]),
        ]),
      );

      setExportStatus(
        truncated
          ? `Exported the first ${rows.length} members. Narrow the search to export the rest.`
          : `Exported ${rows.length} member${rows.length === 1 ? "" : "s"}.`,
      );
    } catch (error) {
      setExportStatus(`Export failed. ${errorText(error)}`);
    } finally {
      setExporting(false);
    }
  };

  return (
    <div>
      <div className="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
        <div className="w-full max-w-sm">
          <Field label="Search members" htmlFor="member-search">
            <Input
              id="member-search"
              type="search"
              value={search}
              onChange={(event) => typeSearch(event.target.value)}
              placeholder="Name or email"
              maxLength={SEARCH_MAX}
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="none"
              spellCheck={false}
              enterKeyHint="search"
              className={cn(inputClass, "bg-paper/80 h-11")}
            />
          </Field>
          {/* The desktop table sorts from its headers; phones get this. */}
          <div className="mt-4 md:hidden">
            <Field label="Sort by" htmlFor="member-sort">
              <select
                id="member-sort"
                value={sort}
                onChange={(event) => changeSort(event.target.value as SortKey)}
                className={cn(inputClass, "bg-paper/80 h-11 w-full px-3")}
              >
                <option value="points">Points</option>
                <option value="name">Name</option>
                <option value="recent">Last check-in</option>
              </select>
            </Field>
          </div>
        </div>

        <div className="hidden flex-col items-start sm:flex sm:items-end">
          <Action
            onClick={() => void exportRoster()}
            disabled={exporting || total === 0}
            className="min-h-11 shadow-xs"
          >
            {exporting ? "Exporting..." : "Export CSV"}
          </Action>
          <p className="text-ink-muted text-body-sm mt-1.5 sm:text-right">
            Exports all matching members to CSV.
          </p>
        </div>
      </div>

      <div className="mt-8" aria-busy={stale}>
        {listing.error ? (
          <Alert variant="destructive" className="border-hairline">
            <AlertTitle>Could not load members.</AlertTitle>
            <AlertDescription>{errorText(listing.error)}</AlertDescription>
          </Alert>
        ) : listing.isPending ? (
          // inert as well as hidden: the sort headers are real buttons, and a
          // focusable control inside an aria-hidden subtree is a trap.
          <div aria-hidden="true" inert>
            <ul className="grid gap-3 md:hidden">
              {Array.from({ length: 4 }, (_, index) => (
                <li
                  key={index}
                  className="border-hairline rounded-lg border px-4 py-4"
                >
                  <Skeleton className="h-4 w-32" />
                  <Skeleton className="mt-2 h-3 w-48" />
                  <Skeleton className="mt-3 h-3 w-24" />
                </li>
              ))}
            </ul>
            <div className="hidden md:block">
              <RosterTable sort={sort} onSort={changeSort}>
                <SkeletonRows />
              </RosterTable>
            </div>
          </div>
        ) : members.length > 0 ? (
          <div
            className={cn(
              "transition-opacity duration-200",
              stale && "opacity-60",
            )}
          >
            <ul className="grid gap-3 md:hidden">
              {members.map((member) => (
                <MemberCard
                  key={member.id}
                  member={member}
                  graduationYear={years?.[member.id]}
                />
              ))}
            </ul>
            <div className="hidden md:block">
              <RosterTable sort={sort} onSort={changeSort}>
                {members.map((member) => (
                  <MemberRow
                    key={member.id}
                    member={member}
                    graduationYear={years?.[member.id]}
                  />
                ))}
              </RosterTable>
            </div>
          </div>
        ) : offset > 0 ? (
          // A page past the end of a result set that shrank. Without this the
          // search empty state claims there are no matches while page 1 has them.
          <EmptyState
            title="Nothing on this page."
            body="The roster is shorter than it was when this page was opened."
          >
            <Action onClick={() => goTo(0)} className="min-h-11">
              Back to the first page
            </Action>
          </EmptyState>
        ) : term.length > 0 ? (
          <EmptyState
            title={`No members match "${term}".`}
            body="Try part of a name, or the email address they sign in with."
          >
            <Action onClick={clearSearch} className="min-h-11">
              Clear the search
            </Action>
          </EmptyState>
        ) : (
          <EmptyState
            title="No members yet."
            body="They appear here after their first sign-in."
          />
        )}
      </div>

      {!listing.error && (
        <div
          className={cn(
            "mt-4 flex flex-wrap items-center justify-between gap-4",
            (total > PAGE_SIZE || offset > 0) &&
              "border-hairline bg-paper/50 rounded-xl border p-4 shadow-xs",
          )}
        >
          {/* The only thing that tells a screen reader the page moved, and the
              one region the export reports into rather than opening a second. */}
          <p
            aria-live="polite"
            className="text-ink-muted text-body-sm font-medium tabular-nums"
          >
            {countLine}
            {exportStatus ? ` · ${exportStatus}` : ""}
          </p>

          <Action
            onClick={() => void exportRoster()}
            disabled={exporting || total === 0}
            className="min-h-11 shadow-xs sm:hidden"
          >
            {exporting ? "Exporting..." : "Export CSV"}
          </Action>

          {/* Both disabled while the rows are stale: `total` still describes
              the previous result set, so Next would page past the end of a
              narrower search that has not landed yet. */}
          {(total > PAGE_SIZE || offset > 0) && (
            <div className="flex items-center gap-2">
              <Action
                disabled={stale || offset === 0}
                onClick={() => goTo(Math.max(0, offset - PAGE_SIZE))}
                className="min-h-11 px-4 text-sm font-semibold"
              >
                Previous
              </Action>
              <Action
                disabled={stale || offset + PAGE_SIZE >= total}
                onClick={() => goTo(offset + PAGE_SIZE)}
                className="min-h-11 px-4 text-sm font-semibold"
              >
                Next
              </Action>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
