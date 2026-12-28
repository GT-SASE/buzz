"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { SaveButton } from "~/app/portal/_components/controls";
import { sectionTitle } from "~/app/portal/_components/styles";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText, isRefused } from "~/rpc/errors";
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
      <div aria-busy="true" aria-live="polite">
        <span className="sr-only">Loading your details.</span>
        <Skeleton className="h-24 w-full rounded" />
      </div>
    );
  }
  if (mine.data === undefined || isRefused(mine.error)) {
    return <QueryError query={mine} />;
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
    <div>
      <h2 className={sectionTitle}>About you</h2>
      <form className="mt-4 grid gap-2 sm:gap-4" onSubmit={onSubmit}>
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
            className="h-11 max-w-40 text-base tabular-nums"
          />
          <p id="graduation-year-hint" className="text-ink-muted text-body-sm">
            Officers see it on the roster.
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
        <SaveButton
          changed={changed}
          saving={save.isPending}
          disabled={invalid}
        >
          Save about you
        </SaveButton>
      </form>
    </div>
  );
}
