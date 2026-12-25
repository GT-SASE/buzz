"use client";

import { useState } from "react";

import { inputClass, SoftButton } from "~/app/portal/_components/controls";
import { cn } from "~/lib/utils";

/** What goes and what stays, said the same way on Settings and on a member's page. */
export function RemovalTerms({ whose }: { whose: "your" | "their" }) {
  return (
    <ul className="text-ink-muted text-body-sm list-disc space-y-1 pl-5">
      <li>
        Deleted: {whose} name, email, photo, resume, graduation year, settings
        and sign-ins.
      </li>
      <li>
        Cancelled: RSVPs, waitlist places, SASE KIN and mentorship sign-ups,
        committee applications and nominations that have not gone to a vote.
      </li>
      <li>
        Kept with no name on them: check-ins, points and election records.
      </li>
      <li>
        This cannot be undone. Signing in with the same Google account later
        makes a new, empty account.
      </li>
    </ul>
  );
}

/**
 * The typed confirmation in front of removing an account. The field is named
 * `confirm`, so a server action can read it from the form.
 */
export function RemoveAccountForm({
  action,
  pending,
  error,
  label,
  onSubmit,
}: {
  action: (form: FormData) => void;
  pending: boolean;
  error: string | null;
  label: string;
  onSubmit?: () => void;
}) {
  const [typed, setTyped] = useState("");

  return (
    <form action={action} onSubmit={onSubmit} className="grid gap-3">
      <label className="grid gap-1.5">
        <span className="text-navy-deep text-body-sm font-semibold">
          Type REMOVE to confirm
        </span>
        <input
          name="confirm"
          value={typed}
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          onChange={(event) => setTyped(event.target.value)}
          className={cn(inputClass, "max-w-56")}
        />
      </label>
      <SoftButton
        type="submit"
        variant="destructive"
        disabled={typed !== "REMOVE" || pending}
        className="min-h-11 w-full sm:w-auto sm:justify-self-start"
      >
        {pending ? "Removing..." : label}
      </SoftButton>
      {error && (
        <p role="alert" className="text-destructive text-body-sm">
          {error}
        </p>
      )}
    </form>
  );
}
