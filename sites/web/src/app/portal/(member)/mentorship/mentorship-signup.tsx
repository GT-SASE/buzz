"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { KinCard } from "~/app/portal/_components/kin-card";
import { PageTitle } from "~/app/portal/_components/page-title";
import { page, ruledList } from "~/app/portal/_components/styles";
import { Alert, AlertDescription } from "~/components/ui/alert";
import { SoftButton } from "~/app/portal/_components/controls";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import {
  mentorshipRole,
  toGroups,
  toMine,
  toMyGroup,
  type Seat,
} from "~/rpc/mentorship";
import { KinGroups, openToJoin } from "./kin-groups";

const roles = [
  {
    value: "mentee" as const,
    title: "Mentee",
    body: "Get advice from an upperclassman.",
  },
  {
    value: "mentor" as const,
    title: "Mentor",
    body: "An upperclassman who meets a mentee and reviews a resume.",
  },
];

export function MentorshipSignup({
  name,
  term,
}: {
  name: string;
  term: string;
}) {
  const mine = useQuery(MentorshipService.method.mine, {}, { select: toMine });

  if (mine.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className={page}>
        <span className="sr-only">Loading SASE KIN signup.</span>
        <div aria-hidden="true" className="max-w-xl">
          <Skeleton className="h-9 w-48 rounded lg:h-12" />
          <Skeleton className="mt-6 h-36 w-full rounded" />
          <Skeleton className="mt-6 h-12 w-full rounded" />
        </div>
      </div>
    );
  }

  if (mine.data === undefined) {
    return <QueryError query={mine} className={page} />;
  }

  return <MentorshipSignupForm name={name} term={term} row={mine.data} />;
}

function MentorshipSignupForm({
  name,
  term,
  row,
}: {
  name: string;
  term: string;
  row: Seat | null;
}) {
  const invalidate = useInvalidate();
  const myGroup = useQuery(
    MentorshipService.method.myGroup,
    {},
    { select: toMyGroup },
  );
  const groups = useQuery(
    MentorshipService.method.groups,
    {},
    { select: toGroups },
  );
  // `KinGroups` below offers a Join button for each of these.
  const canPick = myGroup.data === null && groups.data?.some(openToJoin);
  const [role, setRole] = useState<"mentor" | "mentee">(row?.role ?? "mentee");
  const [note, setNote] = useState(row?.note ?? "");

  const enroll = useMutation(MentorshipService.method.expressInterest, {
    onSuccess: async () => {
      toast.success("Signed up.");
      await invalidate(MentorshipService.method.mine);
    },
  });
  const withdraw = useMutation(MentorshipService.method.withdraw, {
    onSuccess: async () => {
      toast.success("Signup withdrawn.");
      await invalidate(MentorshipService.method.mine);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const locked = row?.status === "enrolled";

  return (
    <div className={page}>
      <PageTitle title="SASE KIN" />
      <div className="max-w-xl">
        {row && row.status !== "withdrawn" && (
          <div className="mt-8">
            <KinCard
              name={name}
              role={row.role}
              points={row.points}
              groupName={myGroup.data?.name}
            />
            {!row.groupId && (
              <p className="text-ink-muted text-body-sm mt-3">
                {row.status === "interested"
                  ? "Signed up."
                  : canPick
                    ? "Pick a kin group below, or an officer can place you."
                    : "An officer can place you."}
              </p>
            )}
          </div>
        )}

        {locked ? (
          // In a group, the line beside Leave group says what to do.
          !row.groupId && (
            <p className="text-ink-muted text-body-sm mt-8">
              Ask an officer to change your role or withdraw.
            </p>
          )
        ) : (
          <form
            className="mt-6 grid gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              const trimmed = note.trim();
              enroll.mutate({
                role: mentorshipRole.value(role),
                note: trimmed ? trimmed : undefined,
              });
            }}
          >
            <fieldset>
              <legend className="text-body-sm text-navy-deep mb-2 font-bold">
                I want to be a
              </legend>
              <div className={ruledList}>
                {roles.map((option) => (
                  <label
                    key={option.value}
                    className="has-[:checked]:bg-dino-pale has-[:focus-visible]:ring-navy hover:bg-cream flex min-h-11 cursor-pointer gap-3 px-3 py-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-inset"
                  >
                    <input
                      type="radio"
                      name="role"
                      value={option.value}
                      checked={role === option.value}
                      onChange={() => setRole(option.value)}
                      className="accent-navy mt-1 size-4 shrink-0"
                    />
                    <span>
                      <span className="text-navy-deep block font-extrabold">
                        {option.title}
                      </span>
                      <span className="text-ink-muted text-body-sm block">
                        {option.body}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>

            <div>
              <Label htmlFor="mentorship-note">Notes for the board</Label>
              <Textarea
                id="mentorship-note"
                value={note}
                onChange={(event) => setNote(event.target.value)}
                maxLength={400}
                rows={3}
                placeholder="Major, year, what you want out of it"
                className="mt-2 text-base"
              />
            </div>

            {enroll.error && (
              <Alert variant="destructive" className="border-2" role="alert">
                <AlertDescription>{errorText(enroll.error)}</AlertDescription>
              </Alert>
            )}

            <SoftButton
              type="submit"
              disabled={enroll.isPending}
              className="h-12 w-full sm:w-auto"
            >
              {enroll.isPending
                ? "Saving..."
                : row && row.status !== "withdrawn"
                  ? "Update signup"
                  : "Sign up"}
            </SoftButton>
          </form>
        )}

        {row?.status === "interested" && (
          <SoftButton
            type="button"
            variant="ghost"
            disabled={withdraw.isPending}
            onClick={() => withdraw.mutate({})}
            className="text-ink-muted mt-4 h-11 px-0"
          >
            Withdraw signup
          </SoftButton>
        )}

        <KinGroups term={term} signedUp={!!row && row.status !== "withdrawn"} />
      </div>
    </div>
  );
}
