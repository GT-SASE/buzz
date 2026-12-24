"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { emptyPanel } from "~/app/portal/_components/styles";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { cn } from "~/lib/utils";
import { toGroups, toMyGroup, type Group } from "~/rpc/mentorship";

export function seatsLabel(group: Group) {
  if (group.capacity === null) return `${group.memberCount} in group`;
  return `${group.memberCount} of ${group.capacity} seats`;
}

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
      toast.success("Welcome to your kin group.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const leave = useMutation(MentorshipService.method.leaveGroup, {
    onSuccess: async () => {
      toast.success("You left the group.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (groups.isPending || myGroup.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className="mt-12 grid gap-3">
        <span className="sr-only">Loading kin groups.</span>
        <Skeleton className="h-6 w-40" />
        <Skeleton className="h-28 w-full rounded-[1.125rem]" />
        <Skeleton className="h-28 w-full rounded-[1.125rem]" />
      </div>
    );
  }

  if (groups.error || myGroup.error) {
    return (
      <QueryError query={groups.error ? groups : myGroup} className="mt-12" />
    );
  }

  const mine = myGroup.data ?? null;
  const all = groups.data ?? [];
  const standings = [...all]
    .filter((group) => group.memberCount > 0)
    .sort((a, b) => b.points - a.points);
  const busy = join.isPending || leave.isPending;

  return (
    <>
      {mine && (
        <section aria-labelledby="my-kin-group" className="mt-12">
          <p className="text-body-sm text-gold-ink font-bold">Your kin group</p>
          <h2
            id="my-kin-group"
            className="text-navy-deep text-h3 mt-2 font-extrabold tracking-tight"
          >
            {mine.name}
          </h2>
          {mine.description && (
            <p className="text-ink-muted text-body mt-2">{mine.description}</p>
          )}
          <ul className="border-navy-deep divide-navy-deep mt-5 divide-y-2 rounded-[1.125rem] border-2">
            {mine.members.map((member) => (
              <li
                key={member.userId}
                className="flex items-start justify-between gap-3 px-4 py-3"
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
          <ConfirmDialog
            title={`Leave ${mine.name}?`}
            body="Your seat opens up for someone else, so you may not get it back if the group fills."
            action="Leave group"
            danger
            onConfirm={() => leave.mutate({})}
          >
            <SoftButton
              type="button"
              variant="ghost"
              disabled={busy}
              className="text-ink-muted mt-3 h-11 px-0"
            >
              {leave.isPending ? "Leaving..." : "Leave this group"}
            </SoftButton>
          </ConfirmDialog>
        </section>
      )}

      <section aria-labelledby="kin-groups" className="mt-12">
        <h2
          id="kin-groups"
          className="text-navy-deep text-h3 font-extrabold tracking-tight"
        >
          {mine ? "All kin groups" : "Pick a kin group"}
          <span className="text-ink-muted ml-2 text-base font-semibold">
            {term}
          </span>
        </h2>
        <p className="text-ink-muted text-body-sm mt-2">
          {mine
            ? "Leave your group first if you want to switch."
            : signedUp
              ? "Join an open group with room. Invite-only groups are placed by an officer."
              : "Sign up above first, then join a group."}
        </p>
        <p className="text-ink-muted text-body-sm mt-2">
          KIN points are separate from event points. An officer adds them after
          your group meets. Groups change every semester. Your signup and KIN
          points last the whole school year.
        </p>

        {all.length === 0 ? (
          <div className={cn(emptyPanel, "mt-6")}>
            <p className="text-navy-deep text-h3 font-extrabold">
              No kin groups yet.
            </p>
            <p className="text-ink-muted text-body-sm max-w-measure mx-auto mt-2">
              Officers set them up at the start of the semester. Your signup
              stays on file until then.
            </p>
          </div>
        ) : (
          <ul className="mt-6 grid gap-4">
            {all.map((group) => {
              const full =
                group.capacity !== null && group.memberCount >= group.capacity;
              const isMine = mine?.id === group.id;
              const canJoin = signedUp && !mine && group.isOpen && !full;

              return (
                <li
                  key={group.id}
                  className="border-navy-deep rounded-[1.125rem] border-2 bg-white p-5"
                >
                  <div className="flex items-start justify-between gap-3">
                    <p className="text-navy-deep text-lg font-extrabold">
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
                    <p className="text-ink-muted text-body-sm mt-2">
                      {group.description}
                    </p>
                  )}
                  <p className="text-ink-muted text-body-sm mt-3">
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
                      className="mt-4 min-h-11"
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
        <section aria-labelledby="kin-standings" className="mt-12">
          <h2
            id="kin-standings"
            className="text-navy-deep text-h3 font-extrabold tracking-tight"
          >
            Group standings
          </h2>
          <ol className="border-navy-deep divide-navy-deep mt-5 divide-y-2 rounded-[1.125rem] border-2">
            {standings.map((group, index) => (
              <li
                key={group.id}
                className="flex items-center justify-between gap-3 px-4 py-3"
              >
                <span className="text-navy-deep min-w-0 font-semibold">
                  <span className="font-poster text-gold-ink mr-3 text-xl tabular-nums">
                    {index + 1}
                  </span>
                  {group.name}
                </span>
                <span className="font-poster text-navy-deep shrink-0 text-xl tabular-nums">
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
