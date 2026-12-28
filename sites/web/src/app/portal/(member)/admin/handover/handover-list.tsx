"use client";

import { useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useRef } from "react";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { RoleBadge } from "~/app/portal/_components/role-badge";
import { RolePicker } from "~/app/portal/_components/role-picker";
import {
  emptyPanel,
  ruledList,
  sectionTitle,
} from "~/app/portal/_components/styles";
import { formatDate } from "~/app/portal/_lib/format";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { isRefused } from "~/rpc/errors";
import { handover, type HandoverRow } from "~/rpc/shapes-a";

/** Advice only: nothing here changes a role by itself. */
function flags(person: HandoverRow, resultsPublished: boolean) {
  return [
    person.graduationPassed && "Graduation year has passed",
    person.graduatesThisYear && "Graduates this year",
    resultsPublished &&
      elected(person).length === 0 &&
      "No seat in these results",
  ].filter((flag) => flag !== false);
}

function elected(person: HandoverRow) {
  return [
    ...person.seats,
    ...person.tiedSeats.map((seat) => `Tied for ${seat}`),
  ];
}

function Person({
  person,
  notes,
  children,
}: {
  person: HandoverRow;
  notes: string[];
  children: React.ReactNode;
}) {
  const name = person.name ?? person.email;

  return (
    <li className="grid gap-3 py-4 xl:grid-cols-[minmax(0,16rem)_minmax(0,1fr)_auto] xl:items-center xl:gap-x-6">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-x-3">
          <Link
            href={`/portal/admin/members/${person.id}`}
            className="text-navy-deep inline-flex min-h-11 min-w-0 items-center font-extrabold break-all hover:underline"
          >
            {name}
          </Link>
          <RoleBadge role={person.role} />
        </div>
        <p className="text-ink-muted text-body-sm break-all">{person.email}</p>
      </div>
      <dl className="text-body-sm grid gap-x-6 gap-y-1 sm:grid-cols-3">
        {[
          ["Graduation year", person.graduationYear ?? "Not set"],
          [
            "Last check-in",
            person.lastCheckInAt ? formatDate(person.lastCheckInAt) : "Never",
          ],
          ["Elected seat", elected(person).join(", ") || "None"],
        ].map(([term, value]) => (
          <div key={term}>
            <dt className="text-ink-muted">{term}</dt>
            <dd className="text-navy-deep font-semibold">{value}</dd>
          </div>
        ))}
      </dl>
      <div className="grid gap-2 sm:flex sm:flex-wrap sm:items-center xl:justify-end">
        {children}
      </div>
      {notes.length > 0 && (
        <ul
          aria-label={`To review for ${name}`}
          className="flex flex-wrap gap-2 xl:col-span-3"
        >
          {notes.map((note) => (
            <li key={note}>
              <Badge
                variant="outline"
                className="text-destructive border-destructive text-body-sm font-semibold whitespace-normal"
              >
                Review: {note}
              </Badge>
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

export function HandoverList({ viewerId }: { viewerId: string }) {
  const query = useQuery(
    MemberService.method.handover,
    {},
    { select: handover },
  );
  // Focus goes to a section's heading after a change made in it.
  const winners = useRef<HTMLHeadingElement>(null);
  const access = useRef<HTMLHeadingElement>(null);

  if (query.isPending) {
    return (
      <div role="status" aria-busy="true" className={ruledList}>
        <span className="sr-only">Loading officers...</span>
        {[0, 1, 2].map((row) => (
          <div key={row} className="grid gap-2 py-4">
            <Skeleton className="h-5 w-40 rounded" />
            <Skeleton className="h-4 w-64 max-w-full rounded" />
          </div>
        ))}
      </div>
    );
  }
  if (query.data === undefined || isRefused(query.error)) {
    return (
      <QueryError
        query={query}
        variant="card"
        title="Could not load the list."
      />
    );
  }

  const { people, resultsPublished, elections, openSeats } = query.data;
  const officers = people.filter((person) => person.role !== "MEMBER");
  const waiting = people.filter((person) => person.role === "MEMBER");
  const superAdmins = officers.filter(
    (person) => person.role === "SUPER_ADMIN",
  ).length;

  return (
    <div className="grid gap-10">
      {superAdmins < 2 && (
        <Alert variant="destructive" className="border-2" role="alert">
          <AlertTitle>There is only one super admin</AlertTitle>
          <AlertDescription>
            <p>
              Only a super admin can change roles. Add a second, so the chapter
              is not locked out when one leaves.
            </p>
          </AlertDescription>
        </Alert>
      )}

      <section aria-labelledby="winners-without-access">
        <h2
          id="winners-without-access"
          ref={winners}
          tabIndex={-1}
          className={sectionTitle}
        >
          Winners without officer access
        </h2>
        {resultsPublished && (
          <p className="text-ink-muted text-body-sm mt-2">
            {`Results used: ${elections.join(", ")}. A special election covers only its seats.`}
          </p>
        )}
        {waiting.length > 0 ? (
          <ul role="list" className={cn(ruledList, "mt-3")}>
            {waiting.map((person) => (
              <Person
                key={`${person.id}:${person.role}`}
                person={person}
                notes={[]}
              >
                <RolePicker
                  memberId={person.id}
                  role={person.role}
                  displayName={person.name ?? person.email}
                  select={false}
                  shortcut={{ role: "ADMIN", label: "Give officer access" }}
                  onSaved={() => winners.current?.focus()}
                />
              </Person>
            ))}
          </ul>
        ) : (
          <p className={cn(emptyPanel, "text-ink-muted mt-4")}>
            {resultsPublished
              ? "Every winner has officer access."
              : "No published results yet."}
          </p>
        )}
        {openSeats.length > 0 && (
          <p className="text-ink-muted text-body-sm mt-3">
            {`No winner: ${openSeats.join(", ")}.`}
          </p>
        )}
      </section>

      <section aria-labelledby="people-with-access">
        <h2
          id="people-with-access"
          ref={access}
          tabIndex={-1}
          className={sectionTitle}
        >
          Officers and super admins
        </h2>
        <ul role="list" className={cn(ruledList, "mt-3")}>
          {officers.map((person) => (
            <Person
              key={`${person.id}:${person.role}`}
              person={person}
              notes={flags(person, resultsPublished)}
            >
              {person.id === viewerId ? (
                <p className="text-ink-muted text-body-sm">
                  You. Another super admin can change your role.
                </p>
              ) : (
                <RolePicker
                  memberId={person.id}
                  role={person.role}
                  displayName={person.name ?? person.email}
                  shortcut={{ role: "MEMBER", label: "Remove access" }}
                  onSaved={() => access.current?.focus()}
                />
              )}
            </Person>
          ))}
        </ul>
      </section>
    </div>
  );
}
