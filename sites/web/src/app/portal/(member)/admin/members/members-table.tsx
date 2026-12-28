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

import { QueryError } from "~/app/portal/_components/query-error";
import {
  Action,
  Field,
  inputClass,
  PageButton,
} from "~/app/portal/_components/controls";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { RoleBadge } from "~/app/portal/_components/role-badge";
import { ruledList } from "~/app/portal/_components/styles";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import { formatCsvTime, formatDate } from "~/app/portal/_lib/format";
import { roleLabel } from "~/app/portal/_lib/roles";
import { Input } from "~/components/ui/input";
import { Skeleton } from "~/components/ui/skeleton";
import { tierFor } from "~/data/portal";
import { cn } from "~/lib/utils";
import { errorText, isRefused } from "~/rpc/errors";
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

/** Name, role, tier, points, last check-in, where the list is wide enough. */
const columns =
  "@2xl:grid-cols-[minmax(0,1fr)_6rem_7.5rem_4.5rem_7.5rem] @2xl:gap-x-4";

function ColumnNames() {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "text-ink-muted hidden pb-2 text-[0.8125rem] font-bold @2xl:grid",
        columns,
      )}
    >
      <span>Name</span>
      <span>Role</span>
      <span>Tier</span>
      <span className="text-right">All-time</span>
      <span className="text-right">Last check-in</span>
    </div>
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
    <li>
      {/* The whole row is the link, so middle-click opens it anywhere. */}
      <Link
        href={`/portal/admin/members/${member.id}`}
        className={cn(
          "hover:bg-cream grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 py-3",
          columns,
        )}
      >
        <span className="min-w-0">
          <span className="text-navy-deep block font-extrabold break-words">
            {member.name ?? "—"}
          </span>
          <span className="text-ink-muted block text-sm wrap-anywhere">
            {member.email}
          </span>
          <span className="text-ink-muted block text-[0.8125rem] tabular-nums">
            {graduationYear !== undefined && (
              <>
                Class of <span>{graduationYear}</span>,{" "}
              </>
            )}
            {member.totalEvents} {member.totalEvents === 1 ? "event" : "events"}
          </span>
        </span>
        <span className="self-start @2xl:self-center">
          <RoleBadge role={member.role} />
        </span>
        <span className="text-ink-muted col-span-2 flex flex-wrap gap-x-3 text-sm tabular-nums @2xl:contents">
          <span>{tierFor(member.totalPoints).name}</span>
          <span className="text-navy-deep font-extrabold @2xl:text-right">
            {member.totalPoints}
            <span className="@2xl:sr-only"> pts all time</span>
          </span>
          <span className="@2xl:text-right">
            <span className="@2xl:sr-only">Last check-in </span>
            {member.lastCheckInAt ? formatDate(member.lastCheckInAt) : "never"}
          </span>
        </span>
      </Link>
    </li>
  );
}

function SkeletonRows() {
  return (
    <ul className={ruledList}>
      {Array.from({ length: 6 }, (_, index) => (
        <li key={index} className="flex items-center gap-4 py-3">
          <div className="grid flex-1 gap-2">
            <Skeleton className="h-4 w-40 rounded" />
            <Skeleton className="h-3 w-52 max-w-full rounded" />
          </div>
          <Skeleton className="h-5 w-16 rounded-sm" />
          <Skeleton className="h-4 w-24 rounded" />
        </li>
      ))}
    </ul>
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
  // A failed refetch keeps the rows it already has. A new search, sort or page
  // that fails has none: the previous page's placeholder goes with the error.
  const failed =
    !listing.isPending &&
    (listing.data === undefined || isRefused(listing.error));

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
          [
            "Name",
            "Email",
            "Role",
            "Points",
            "Events",
            "Last check-in (Atlanta time)",
          ],
          ...rows.map((row) => [
            row.name ?? "",
            row.email,
            roleLabel(roleName(row.role)),
            row.totalPoints,
            row.totalEvents,
            row.lastCheckInAt
              ? formatCsvTime(maybeInstant(row.lastCheckInAt)!)
              : "",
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
    <div className="mt-5">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-56 flex-1">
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
              className={cn(inputClass, "h-11")}
            />
          </Field>
        </div>
        <div className="min-w-40 flex-1 sm:flex-none">
          <Field label="Sort by" htmlFor="member-sort">
            <select
              id="member-sort"
              value={sort}
              onChange={(event) => changeSort(event.target.value as SortKey)}
              className={cn(inputClass, "h-11 w-full bg-white px-3")}
            >
              <option value="points">Points</option>
              <option value="name">Name</option>
              <option value="recent">Last check-in</option>
            </select>
          </Field>
        </div>
        <Action
          onClick={() => void exportRoster()}
          disabled={exporting || total === 0}
          className="min-h-11"
        >
          {exporting ? "Exporting..." : "Export CSV"}
        </Action>
      </div>

      <div className="@container mt-6" aria-busy={stale}>
        {failed ? (
          <QueryError
            query={listing}
            variant="card"
            title="Could not load members."
          />
        ) : listing.isPending ? (
          <div aria-hidden="true">
            <SkeletonRows />
          </div>
        ) : members.length > 0 ? (
          <div
            className={cn(
              "transition-opacity duration-200",
              stale && "opacity-60",
            )}
          >
            <ColumnNames />
            <ul aria-label="Members" className={ruledList}>
              {members.map((member) => (
                <MemberRow
                  key={member.id}
                  member={member}
                  graduationYear={years?.[member.id]}
                />
              ))}
            </ul>
          </div>
        ) : offset > 0 ? (
          // A page past the end of a result set that shrank. Without this the
          // search empty state claims there are no matches while page 1 has them.
          <EmptyState title="Nothing on this page." headingLevel="h2">
            <Action onClick={() => goTo(0)} className="min-h-11">
              Back to the first page
            </Action>
          </EmptyState>
        ) : term.length > 0 ? (
          <EmptyState title={`No members match "${term}".`} headingLevel="h2">
            <Action onClick={clearSearch} className="min-h-11">
              Clear the search
            </Action>
          </EmptyState>
        ) : (
          <EmptyState title="No members yet." headingLevel="h2" />
        )}
      </div>

      {!failed && (
        <div className="mt-4 flex flex-wrap items-center justify-between gap-4">
          {/* The only thing that tells a screen reader the page moved, and the
              one region the export reports into rather than opening a second. */}
          <p
            aria-live="polite"
            className="text-ink-muted text-body-sm font-medium tabular-nums"
          >
            {countLine}
            {exportStatus ? ` · ${exportStatus}` : ""}
          </p>

          {/* Both disabled while the rows are stale: `total` still describes
              the previous result set, so Next would page past the end of a
              narrower search that has not landed yet. */}
          {(total > PAGE_SIZE || offset > 0) && (
            <div className="flex items-center gap-2">
              <PageButton
                disabled={stale || offset === 0}
                onClick={() => goTo(Math.max(0, offset - PAGE_SIZE))}
                className="min-h-11 px-4"
              >
                Previous
              </PageButton>
              <PageButton
                disabled={stale || offset + PAGE_SIZE >= total}
                onClick={() => goTo(offset + PAGE_SIZE)}
                className="min-h-11 px-4"
              >
                Next
              </PageButton>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
