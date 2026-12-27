"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useEffect } from "react";
import { toast } from "sonner";

import {
  AnnouncementService,
  type AnnouncementServiceGetResponse,
} from "@buzz/contract/gen/buzz/v1/announcement_pb";

import { ChangedElsewhere } from "~/app/portal/_components/changed-elsewhere";
import { QueryError } from "~/app/portal/_components/query-error";
import { Action, Field, inputClass } from "~/app/portal/_components/controls";
import { useServerDraft } from "~/app/portal/_lib/use-server-draft";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, isConflict, isOffline } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { HREF_MAX, LABEL_MAX, MESSAGE_MAX } from "./limits";
import { revalidateAnnouncement } from "./revalidate-announcement";

type Banner = {
  enabled: boolean;
  message: string;
  linkLabel: string;
  linkHref: string;
};

/** A banner as Go stores it: the texts trimmed. */
const stored = (banner: Banner): Banner => ({
  enabled: banner.enabled,
  message: banner.message.trim(),
  linkLabel: banner.linkLabel.trim(),
  linkHref: banner.linkHref.trim(),
});

export function AnnouncementForm() {
  const saved = useQuery(AnnouncementService.method.get, {});

  if (saved.isPending) {
    return (
      <div aria-hidden="true" className="grid gap-5 lg:w-1/2">
        <Skeleton className="h-28 w-full rounded" />
        <Skeleton className="h-11 w-full rounded" />
        <Skeleton className="h-11 w-full rounded" />
      </div>
    );
  }
  // Only before the first answer: a failed refetch must not drop what is typed.
  if (!saved.data) {
    return <QueryError query={saved} className="text-body-sm" />;
  }
  return <AnnouncementFields saved={saved.data} />;
}

function AnnouncementFields({
  saved,
}: {
  saved: AnnouncementServiceGetResponse;
}) {
  const invalidate = useInvalidate();
  const save = useMutation(AnnouncementService.method.set, {
    // The draft as it was sent: more may be typed while the save runs.
    // Typed, or `draft` and `save` would each be inferred from the other.
    onMutate: (): Banner => draft,
    onSuccess: async (_response, _request, sent) => {
      markSaved(sent, JSON.stringify(stored(sent)));
      toast.success(
        sent.enabled ? "Banner is live." : "Banner saved and switched off.",
      );
      await Promise.all([
        invalidate(AnnouncementService.method.get),
        dropCache(
          revalidateAnnouncement,
          "The public site may take a moment to show the banner.",
        ),
      ]);
    },
    // A refused input arrives as protovalidate's violations; show the first sentence.
    onError: async (error) => {
      toast.error(errorText(error));
      // Theirs, for the notice, or this save when only the answer was lost.
      if (isConflict(error) || isOffline(error)) {
        await invalidate(AnnouncementService.method.get);
      }
    },
  });

  const latest: Banner = {
    enabled: saved.enabled,
    message: saved.message,
    linkLabel: saved.linkLabel,
    linkHref: saved.linkHref,
  };
  const {
    draft,
    setDraft,
    dirty,
    changed,
    revision,
    markSent,
    markSaved,
    load,
  } = useServerDraft<Banner>(
    latest,
    save.isPending,
    stored,
    JSON.stringify(latest),
  );
  const set = <K extends keyof typeof draft>(
    key: K,
    value: (typeof draft)[K],
  ) => setDraft((current) => ({ ...current, [key]: value }));

  // Closing or reloading the tab would drop what is typed.
  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const message = draft.message.trim();
  const hasLabel = draft.linkLabel.trim() !== "";
  const hasHref = draft.linkHref.trim() !== "";
  const showsLink = hasLabel && hasHref;
  // A link needs both halves; Go refuses one without the other, so say so
  // beside the fields instead of after a round trip.
  const halfLink = hasLabel !== hasHref;

  return (
    <form
      className="grid gap-8 lg:grid-cols-2"
      onSubmit={(event) => {
        event.preventDefault();
        if (message === "" || halfLink) return;
        markSent(draft);
        save.mutate({
          ...draft,
          message,
          opened: JSON.parse(revision) as Banner,
        });
      }}
    >
      <div className="grid content-start gap-5">
        {changed && (
          <ChangedElsewhere what="the banner" refused onLoad={load} />
        )}
        <Field
          label="Message"
          htmlFor="banner-message"
          hint={`${draft.message.length} of ${MESSAGE_MAX}`}
        >
          <textarea
            id="banner-message"
            required
            rows={3}
            maxLength={MESSAGE_MAX}
            value={draft.message}
            onChange={(event) => set("message", event.target.value)}
            className={inputClass}
          />
        </Field>
        <Field
          label="Link label"
          htmlFor="banner-link-label"
          hint="Optional. Leave both empty for no link."
        >
          <input
            id="banner-link-label"
            maxLength={LABEL_MAX}
            value={draft.linkLabel}
            aria-invalid={halfLink && !hasLabel}
            onChange={(event) => set("linkLabel", event.target.value)}
            className={cn(
              inputClass,
              halfLink && !hasLabel && "border-destructive",
            )}
          />
        </Field>
        <Field
          label="Link address"
          htmlFor="banner-link-href"
          hint="A path such as /events, or a full https:// address."
        >
          <input
            id="banner-link-href"
            maxLength={HREF_MAX}
            value={draft.linkHref}
            aria-invalid={halfLink && !hasHref}
            onChange={(event) => set("linkHref", event.target.value)}
            className={cn(
              inputClass,
              halfLink && !hasHref && "border-destructive",
            )}
          />
        </Field>
        {halfLink && (
          <p role="status" className="text-destructive text-body-sm -mt-2">
            {hasLabel
              ? "Add the link address, or clear the label."
              : "Add the link label, or clear the address."}
          </p>
        )}
        <label className="text-navy-deep flex min-h-11 items-center gap-3 text-sm font-semibold">
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(event) => set("enabled", event.target.checked)}
            className="size-4 shrink-0"
          />
          Show the banner on the public site
        </label>
        <p className="text-ink-muted text-body-sm">
          Saving a change shows it again to visitors who dismissed it.
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <Action
            type="submit"
            tone="primary"
            disabled={save.isPending || message === "" || halfLink}
          >
            {save.isPending ? "Saving..." : "Save banner"}
          </Action>
          {/* Always mounted, so the words are announced when they appear. */}
          <p role="status" className="text-ink-muted text-body-sm font-medium">
            {dirty ? "You have unsaved changes." : ""}
          </p>
        </div>
      </div>

      <section aria-label="Preview" className="min-w-0">
        <p className="text-body-sm text-navy-deep font-bold">
          Preview{draft.enabled ? "" : " (switched off)"}
        </p>
        <div className="bg-navy-deep text-body-sm mt-2 rounded px-5 py-3 leading-snug text-white">
          {message || "Your message"}
          {showsLink && (
            <>
              {" "}
              <span className="text-gold-bright font-semibold underline decoration-2 underline-offset-4">
                {draft.linkLabel.trim()}
              </span>
            </>
          )}
        </div>
      </section>
    </form>
  );
}
