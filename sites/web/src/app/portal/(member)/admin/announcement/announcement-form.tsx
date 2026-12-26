"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import {
  AnnouncementService,
  type AnnouncementServiceGetResponse,
} from "@buzz/contract/gen/buzz/v1/announcement_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action, Field, inputClass } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { HREF_MAX, LABEL_MAX, MESSAGE_MAX } from "./limits";
import { revalidateAnnouncement } from "./revalidate-announcement";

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
  if (saved.isError) {
    return <QueryError query={saved} className="text-body-sm" />;
  }
  const { updatedAt } = saved.data;
  return (
    // A new version of the banner is a new form, as a new `updatedAt` was.
    <AnnouncementFields
      key={updatedAt ? `${updatedAt.seconds}.${updatedAt.nanos}` : "new"}
      saved={saved.data}
    />
  );
}

function AnnouncementFields({
  saved,
}: {
  saved: AnnouncementServiceGetResponse;
}) {
  const invalidate = useInvalidate();
  const [draft, setDraft] = useState({
    enabled: saved.enabled,
    message: saved.message,
    linkLabel: saved.linkLabel,
    linkHref: saved.linkHref,
  });
  const set = <K extends keyof typeof draft>(
    key: K,
    value: (typeof draft)[K],
  ) => setDraft((current) => ({ ...current, [key]: value }));

  const save = useMutation(AnnouncementService.method.set, {
    onSuccess: async () => {
      toast.success(
        draft.enabled ? "Banner is live." : "Banner saved and switched off.",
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
    onError: (error) => toast.error(errorText(error)),
  });

  const message = draft.message.trim();
  const hasLabel = draft.linkLabel.trim() !== "";
  const hasHref = draft.linkHref.trim() !== "";
  const showsLink = hasLabel && hasHref;
  // A link needs both halves; Go refuses one without the other, so say so
  // beside the fields instead of after a round trip.
  const halfLink = hasLabel !== hasHref;
  const dirty =
    draft.enabled !== saved.enabled ||
    draft.message !== saved.message ||
    draft.linkLabel !== saved.linkLabel ||
    draft.linkHref !== saved.linkHref;

  return (
    <form
      className="grid gap-8 lg:grid-cols-2"
      onSubmit={(event) => {
        event.preventDefault();
        if (message === "" || halfLink) return;
        save.mutate({ ...draft, message });
      }}
    >
      <div className="grid content-start gap-5">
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
