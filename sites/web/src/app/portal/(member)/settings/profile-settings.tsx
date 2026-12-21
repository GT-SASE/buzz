"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { SoftButton } from "~/app/portal/_components/controls";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

/** `""` means unset; anything else is a year the router range-checks. */
function parseYear(text: string) {
  const trimmed = text.trim();
  return trimmed === "" ? null : Number(trimmed);
}

export function ProfileSettings() {
  const mine = useQuery(MemberService.method.profile, {});

  if (mine.isPending) {
    return (
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 pb-10 sm:px-6"
      >
        <span className="sr-only">Loading your details.</span>
        <Skeleton className="h-24 w-full rounded-lg" />
      </div>
    );
  }
  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 pb-10" />;
  }
  return <ProfileFields saved={mine.data.graduationYear ?? null} />;
}

function ProfileFields({ saved }: { saved: number | null }) {
  const invalidate = useInvalidate();
  const [text, setText] = useState(saved === null ? "" : String(saved));

  const save = useMutation(MemberService.method.setProfile, {
    onSuccess: async (next) => {
      toast.success("Profile saved.");
      setText(
        next.graduationYear === undefined ? "" : String(next.graduationYear),
      );
      await invalidate(MemberService.method.profile);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const year = parseYear(text);
  const invalid =
    year !== null && !(Number.isInteger(year) && year >= 2000 && year <= 2100);
  const changed = year !== saved;

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    // Unset clears it.
    if (!invalid) save.mutate({ graduationYear: year ?? undefined });
  }

  return (
    <div className="mx-auto w-full max-w-lg px-5 pb-10 sm:px-6">
      <h2 className="font-display text-navy text-h3 font-bold tracking-tight">
        About you.
      </h2>
      <form className="mt-4 grid gap-4" onSubmit={onSubmit}>
        <div className="grid gap-2">
          <Label htmlFor="graduation-year">Graduation year</Label>
          <Input
            id="graduation-year"
            name="graduationYear"
            inputMode="numeric"
            placeholder="2028"
            value={text}
            readOnly={save.isPending}
            aria-invalid={invalid}
            aria-describedby={
              invalid ? "graduation-year-error" : "graduation-year-hint"
            }
            onChange={(event) => setText(event.target.value)}
            className="max-w-40 text-base tabular-nums"
          />
          <p id="graduation-year-hint" className="text-ink-muted text-body-sm">
            Officers see it on the roster. Leave it blank to keep it unset.
          </p>
          {invalid && (
            <p
              id="graduation-year-error"
              role="alert"
              className="text-destructive text-body-sm"
            >
              Enter a year from 2000 to 2100.
            </p>
          )}
        </div>
        <SoftButton
          type="submit"
          disabled={save.isPending || !changed || invalid}
          className="bg-navy hover:bg-navy-deep h-12 w-full rounded-md font-semibold text-white sm:w-auto"
        >
          {save.isPending ? "Saving..." : "Save about you"}
        </SoftButton>
      </form>
    </div>
  );
}
