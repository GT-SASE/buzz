"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { KinCard } from "~/app/portal/_components/kin-card";
import { Alert, AlertDescription } from "~/components/ui/alert";
import { SoftButton } from "~/app/portal/_components/controls";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { mentorshipRole, toMine, toMyGroup, type Seat } from "~/rpc/mentorship";
import { KinGroups } from "./kin-groups";

const roles = [
  {
    value: "mentee" as const,
    title: "Mentee",
    body: "You want advice from an upperclassman.",
  },
  {
    value: "mentor" as const,
    title: "Mentor",
    body: "You are an upperclassman who can meet with a mentee and review a resume.",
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
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 py-10 sm:px-6 sm:py-14"
      >
        <span className="sr-only">Loading SASE KIN signup.</span>
        <Skeleton className="h-4 w-24 rounded-full" />
        <Skeleton className="mt-3 h-10 w-64 rounded-lg" />
        <Skeleton className="mt-4 h-16 w-full rounded-lg" />
        <Skeleton className="mt-8 h-28 w-full rounded-lg" />
      </div>
    );
  }

  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 py-10" />;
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
  const [role, setRole] = useState<"mentor" | "mentee">(row?.role ?? "mentee");
  const [note, setNote] = useState(row?.note ?? "");

  const enroll = useMutation(MentorshipService.method.expressInterest, {
    onSuccess: async () => {
      toast.success("You're on the list.");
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
    <div className="mx-auto w-full max-w-lg px-5 py-10 sm:px-6 sm:py-14">
      <p className="text-eyebrow tracking-caps text-gold-ink font-semibold uppercase">
        SASE KIN · {term}
      </p>
      <h1 className="font-display text-navy text-h2 mt-3 font-bold tracking-tight">
        Find your kin.
      </h1>
      <p className="text-ink-muted text-body mt-4">
        Sign up as a mentor or mentee, then join a kin group below.
      </p>

      {row && row.status !== "withdrawn" && (
        <div className="mt-8">
          <KinCard
            name={name}
            role={row.role}
            points={row.points}
            groupName={myGroup.data?.name}
          />
          <p className="text-ink-muted text-body-sm mt-3">
            {row.status === "interested"
              ? "Signed up. Pick a kin group below."
              : row.groupId
                ? "In a kin group."
                : "Enrolled for the year. Pick a kin group for this semester below, or an officer can place you."}
          </p>
        </div>
      )}

      {locked ? (
        <p className="text-ink-muted text-body-sm mt-8">
          {row.groupId
            ? "Leave your kin group below to change your role or withdraw."
            : "Ask an officer to change your role or withdraw."}
        </p>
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
          <fieldset className="grid gap-3">
            <legend className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase">
              I want to be a
            </legend>
            {roles.map((option) => (
              <label
                key={option.value}
                className="border-hairline has-[:checked]:border-navy has-[:checked]:bg-cream has-[:focus-visible]:ring-navy flex min-h-11 cursor-pointer gap-3 rounded-lg border p-4 has-[:focus-visible]:ring-2"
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
                  <span className="text-navy block font-semibold">
                    {option.title}
                  </span>
                  <span className="text-ink-muted text-body-sm mt-1 block">
                    {option.body}
                  </span>
                </span>
              </label>
            ))}
          </fieldset>

          <div>
            <Label htmlFor="mentorship-note">
              Anything the board should know
            </Label>
            <Textarea
              id="mentorship-note"
              value={note}
              onChange={(event) => setNote(event.target.value)}
              maxLength={400}
              rows={3}
              placeholder="Major, year, what you want out of it"
              className="border-hairline mt-2 text-base"
            />
          </div>

          {enroll.error && (
            <Alert
              variant="destructive"
              className="border-hairline"
              role="alert"
            >
              <AlertDescription>{errorText(enroll.error)}</AlertDescription>
            </Alert>
          )}

          <SoftButton
            type="submit"
            disabled={enroll.isPending}
            className="bg-navy hover:bg-navy-deep h-12 w-full rounded-md font-semibold text-white sm:w-auto"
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
  );
}
