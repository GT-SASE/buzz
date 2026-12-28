"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import {
  display,
  emptyPanel,
  ruledList,
  sectionTitle,
} from "~/app/portal/_components/styles";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText, isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { cn } from "~/lib/utils";
import { toGroups, toMyGroup, type Group } from "~/rpc/mentorship";

export function seatsLabel(group: Group) {
  if (group.capacity === null) return `${group.memberCount} in group`;
  return `${group.memberCount} of ${group.capacity} seats`;
}

const isFull = (group: Group) =>
  group.capacity !== null && group.memberCount >= group.capacity;

/** Whether a member who is signed up and in no group can join this one. */
export const openToJoin = (group: Group) => group.isOpen && !isFull(group);

export function KinGroups({
  signedUp,
  term,
}: {
  signedUp: boolean;
  term: string;
}) {
  const invalidate = useInvalidate();
  const groups = useQuery(
    MentorshipService.method.groups,
    {},
    { select: toGroups },
  );
  const myGroup = useQuery(
    MentorshipService.method.myGroup,
    {},
    { select: toMyGroup },
  );

  const refresh = () =>
    invalidate(
      MentorshipService.method.mine,
      MentorshipService.method.groups,
      MentorshipService.method.myGroup,
    );

  const join = useMutation(MentorshipService.method.joinGroup, {
    onSuccess: async () => {
      toast.success("Joined.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const leave = useMutation(MentorshipService.method.leaveGroup, {
    onSuccess: async () => {
      toast.success("Left the group.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (groups.isPending || myGroup.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className="mt-10">
        <span className="sr-only">Loading kin groups.</span>
        <Skeleton className="h-6 w-40 rounded" />
        <div aria-hidden="true" className={cn(ruledList, "mt-3")}>
          {[0, 1].map((row) => (
            <div key={row} className="grid gap-2 py-4">
              <Skeleton className="h-5 w-40 rounded" />
              <Skeleton className="h-4 w-56 max-w-full rounded" />
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (
    groups.data === undefined ||
    myGroup.data === undefined ||
    isRefused(groups.error) ||
    isRefused(myGroup.error)
  ) {
    return (
      <QueryError
        query={
          groups.data === undefined || isRefused(groups.error)
            ? groups
            : myGroup
        }
        className="mt-10"
      />
    );
  }

  const mine = myGroup.data;
  const all = groups.data;
  const standings = [...all]
    .filter((group) => group.memberCount > 0)
    .sort((a, b) => b.points - a.points);
  const busy = join.isPending || leave.isPending;

  return (
    <>
      {mine && (
        <section aria-labelledby="my-kin-group" className="mt-10">
          <h2 id="my-kin-group" className={sectionTitle}>
            {mine.name}
          </h2>
          {mine.description && (
            <p className="text-ink-muted text-body mt-2">{mine.description}</p>
          )}
          <ul className={cn(ruledList, "mt-3")}>
            {mine.members.map((member) => (
              <li
                key={member.userId}
                className="flex items-start justify-between gap-3 py-3"
              >
                <div className="min-w-0">
                  <p className="text-navy-deep font-semibold">
                    {member.name ?? member.email}
                  </p>
                  <a
                    href={`mailto:${member.email}`}
                    className="text-ink-muted text-body-sm hover:text-navy-deep break-all underline-offset-2 hover:underline"
                  >
                    {member.email}
                  </a>
                </div>
                <div className="shrink-0 text-right">
                  <Badge variant="secondary" className="capitalize">
                    {member.role}
                  </Badge>
                  <p className="text-ink-muted text-body-sm mt-1 tabular-nums">
                    {member.points} pts
                  </p>
                </div>
              </li>
            ))}
          </ul>
          <div className="mt-3 flex flex-wrap items-center gap-x-4">
            <ConfirmDialog
              title={`Leave ${mine.name}?`}
              body="If the group fills, you may not get your seat back."
              action="Leave group"
              danger
              onConfirm={() => leave.mutate({})}
            >
              <SoftButton
                type="button"
                variant="ghost"
                disabled={busy}
                className="text-ink-muted h-11 px-0"
              >
                {leave.isPending ? "Leaving..." : "Leave group"}
              </SoftButton>
            </ConfirmDialog>
            <p className="text-ink-muted text-body-sm">
              Leave your group to switch, change role or withdraw.
            </p>
          </div>
        </section>
      )}

      <section aria-labelledby="kin-groups" className="mt-10">
        <h2 id="kin-groups" className={sectionTitle}>
          {mine ? "All kin groups" : "Pick a kin group"}
          <span className="text-ink-muted ml-2 text-base font-semibold">
            {term}
          </span>
        </h2>
        {!mine && (
          <p className="text-ink-muted text-body-sm mt-2">
            {signedUp
              ? "An officer places members in invite-only groups."
              : "Sign up above first."}
          </p>
        )}
        <p className="text-ink-muted text-body-sm mt-1">
          Groups change every semester; signups and points last the school year.
        </p>

        {all.length === 0 ? (
          <div className={cn(emptyPanel, "mt-4")}>
            <p className={sectionTitle}>No kin groups yet</p>
          </div>
        ) : (
          <ul className={cn(ruledList, "mt-4")}>
            {all.map((group) => {
              const full = isFull(group);
              const isMine = mine?.id === group.id;
              const canJoin = signedUp && !mine && openToJoin(group);

              return (
                <li key={group.id} className="py-4">
                  <div className="flex items-start justify-between gap-3">
                    <p className="text-navy-deep min-w-0 text-lg font-extrabold break-words">
                      {group.name}
                    </p>
                    <Badge
                      variant="secondary"
                      className="shrink-0 font-semibold"
                    >
                      {isMine
                        ? "Your group"
                        : !group.isOpen
                          ? "Invite-only"
                          : full
                            ? "Full"
                            : "Open"}
                    </Badge>
                  </div>
                  {group.description && (
                    <p className="text-ink-muted text-body-sm mt-1">
                      {group.description}
                    </p>
                  )}
                  <p className="text-ink-muted text-body-sm mt-1">
                    {seatsLabel(group)} ·{" "}
                    <span className="text-navy-deep font-semibold tabular-nums">
                      {group.points} KIN pts
                    </span>
                  </p>
                  {group.mentors.length > 0 && (
                    <p className="text-ink-muted text-body-sm mt-1">
                      Mentors: {group.mentors.join(", ")}
                    </p>
                  )}
                  {canJoin && (
                    <SoftButton
                      type="button"
                      disabled={busy}
                      onClick={() => join.mutate({ groupId: group.id })}
                      className="mt-3 h-auto min-h-11 max-w-full py-2 whitespace-normal"
                    >
                      Join {group.name}
                    </SoftButton>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {standings.length > 1 && (
        <section aria-labelledby="kin-standings" className="mt-10">
          <h2 id="kin-standings" className={sectionTitle}>
            Group standings
          </h2>
          <ol className={cn(ruledList, "mt-3")}>
            {standings.map((group, index) => (
              <li
                key={group.id}
                className="flex items-center justify-between gap-3 py-3"
              >
                <span className="text-navy-deep min-w-0 font-extrabold">
                  <span className={cn(display, "mr-3 text-xl")}>
                    {index + 1}
                  </span>
                  {group.name}
                </span>
                <span className={cn(display, "shrink-0 text-xl")}>
                  {group.points}
                </span>
              </li>
            ))}
          </ol>
        </section>
      )}
    </>
  );
}
