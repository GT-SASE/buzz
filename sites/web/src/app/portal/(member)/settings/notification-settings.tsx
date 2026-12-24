"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { SoftButton } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type Prefs = { eventEmails: boolean; electionEmails: boolean };

export function NotificationSettings() {
  const mine = useQuery(NotificationService.method.mine, {});

  if (mine.isPending) {
    return (
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 pb-10 sm:px-6"
      >
        <span className="sr-only">Loading settings.</span>
        <Skeleton className="h-8 w-48" />
        <Skeleton className="mt-4 h-24 w-full rounded-[1.125rem]" />
      </div>
    );
  }

  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 pb-10" />;
  }

  return <SettingsFields saved={mine.data} />;
}

const switches = [
  {
    name: "eventEmails",
    title: "Event changes",
    body: "When an event you RSVPed to moves, changes place or is cancelled. Turned off, your calendar keeps the old entry.",
  },
  {
    name: "electionEmails",
    title: "Elections",
    body: "When nominations open, voting opens and results are published.",
  },
] as const;

function SettingsFields({ saved }: { saved: Prefs }) {
  const invalidate = useInvalidate();
  const [prefs, setPrefs] = useState<Prefs>({
    eventEmails: saved.eventEmails,
    electionEmails: saved.electionEmails,
  });

  const save = useMutation(NotificationService.method.save, {
    onSuccess: async (next) => {
      toast.success("Settings saved.");
      setPrefs({
        eventEmails: next.eventEmails,
        electionEmails: next.electionEmails,
      });
      await invalidate(NotificationService.method.mine);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const changed =
    prefs.eventEmails !== saved.eventEmails ||
    prefs.electionEmails !== saved.electionEmails;

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    save.mutate(prefs);
  }

  return (
    <div className="mx-auto w-full max-w-lg px-5 pb-10 sm:px-6">
      <h2 className="text-navy-deep border-navy-deep border-b-2 pb-2 text-xl font-extrabold tracking-tight">
        Email from the chapter.
      </h2>
      <p className="text-ink-muted text-body-sm mt-2">
        Choose which updates reach your inbox.
      </p>

      <form className="mt-4 grid gap-4" onSubmit={onSubmit}>
        <fieldset className="grid gap-3">
          <legend className="sr-only">Optional emails</legend>
          {switches.map(({ name, title, body }) => (
            <label
              key={name}
              className="border-navy-deep has-[:focus-visible]:ring-navy hover:bg-dino-pale flex min-h-11 cursor-pointer gap-3 rounded-[1.125rem] border-2 p-4 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-offset-2 motion-safe:active:translate-y-px"
            >
              <input
                type="checkbox"
                name={name}
                checked={prefs[name]}
                disabled={save.isPending}
                onChange={(event) =>
                  setPrefs({ ...prefs, [name]: event.target.checked })
                }
                className="accent-navy mt-1 size-4 shrink-0"
              />
              <span>
                <span className="text-navy-deep block font-semibold">
                  {title}
                </span>
                <span className="text-ink-muted text-body-sm mt-1 block">
                  {body}
                </span>
              </span>
            </label>
          ))}
        </fieldset>

        <div className="border-navy-deep bg-dino-pale rounded-[1.125rem] border-2 p-4">
          <p className="text-navy-deep font-semibold">Committee application</p>
          <p className="text-ink-muted text-body-sm mt-1">
            You always get the decision on an application you submitted. This
            cannot be turned off.
          </p>
        </div>

        <SoftButton
          type="submit"
          disabled={save.isPending || !changed}
          className="h-12 w-full sm:w-auto"
        >
          {save.isPending ? "Saving..." : "Save email settings"}
        </SoftButton>
      </form>
    </div>
  );
}
