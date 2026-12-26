"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { SaveButton } from "~/app/portal/_components/controls";
import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type Prefs = { eventEmails: boolean; electionEmails: boolean };

export function NotificationSettings() {
  const mine = useQuery(NotificationService.method.mine, {});

  if (mine.isPending) {
    return (
      <div aria-busy="true" aria-live="polite">
        <span className="sr-only">Loading settings.</span>
        <Skeleton className="h-6 w-32 rounded" />
        <Skeleton className="mt-3 h-32 w-full rounded" />
      </div>
    );
  }

  if (mine.error) {
    return <QueryError query={mine} />;
  }

  return <SettingsFields saved={mine.data} />;
}

const switches = [
  {
    name: "eventEmails",
    title: "Event changes",
    body: "When an event you RSVPed to moves or is cancelled. If off, your calendar keeps the old entry.",
  },
  {
    name: "electionEmails",
    title: "Elections",
    body: "Nominations, voting and results.",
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
    <div>
      <h2 className={sectionTitle}>Emails</h2>

      <form className="mt-4 grid gap-2 sm:gap-4" onSubmit={onSubmit}>
        <fieldset className={ruledList}>
          <legend className="sr-only">Optional emails</legend>
          {switches.map(({ name, title, body }) => (
            <label
              key={name}
              className="has-[:focus-visible]:ring-navy hover:bg-cream flex min-h-11 cursor-pointer gap-3 px-2 py-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-inset"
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
                <span className="text-navy-deep block font-extrabold">
                  {title}
                </span>
                <span className="text-ink-muted text-body-sm block">
                  {body}
                </span>
              </span>
            </label>
          ))}
        </fieldset>

        <div>
          <p className="text-navy-deep font-extrabold">Committee application</p>
          <p className="text-ink-muted text-body-sm">
            You always get the decision on your application.
          </p>
        </div>

        <SaveButton changed={changed} saving={save.isPending}>
          Save email settings
        </SaveButton>
      </form>
    </div>
  );
}
