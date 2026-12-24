"use client";

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type Dispatch, type SetStateAction } from "react";
import { toast } from "sonner";

import {
  SiteContentService,
  type SiteContentSchema,
  type SiteContentServiceGetResponse,
} from "@buzz/contract/gen/buzz/v1/site_content_pb";

import { Action } from "~/app/portal/_components/controls";
import { QueryError } from "~/app/portal/_components/query-error";
import { Skeleton } from "~/components/ui/skeleton";
import type { SiteSection, SiteSections } from "~/lib/site-content";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, violations } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { revalidateSiteContent } from "./revalidate-site-content";

export type ContentInit = MessageInitShape<typeof SiteContentSchema>["section"];

/** One section's form: what it edits, and what it saves. */
export type SectionSpec<K extends SiteSection, D> = {
  section: K;
  /** What the Save button and the confirmation call it, as written mid-sentence. */
  name: string;
  toDraft: (saved: SiteSections[K]) => D;
  toContent: (draft: D) => ContentInit;
  Fields: (props: {
    draft: D;
    setDraft: Dispatch<SetStateAction<D>>;
  }) => React.ReactNode;
};

/** `fallback` is the text built into the site, shown until the first save. */
export function SectionEditor<K extends SiteSection, D>({
  spec,
  fallback,
}: {
  spec: SectionSpec<K, D>;
  fallback: SiteSections[K];
}) {
  const saved = useQuery(SiteContentService.method.get, {
    section: spec.section,
  });
  // A new generation is a new form, from what is saved then. A refetch alone
  // never resets what the officer is typing.
  const [generation, setGeneration] = useState(0);

  if (saved.isPending) return <Skeleton className="h-40 w-full" />;
  if (!saved.data) {
    return <QueryError query={saved} className="text-body-sm" />;
  }
  return (
    <SectionForm
      key={generation}
      spec={spec}
      fallback={fallback}
      latest={saved.data}
      reload={() => setGeneration((n) => n + 1)}
    />
  );
}

function SectionForm<K extends SiteSection, D>({
  spec,
  fallback,
  latest,
  reload,
}: {
  spec: SectionSpec<K, D>;
  fallback: SiteSections[K];
  latest: SiteContentServiceGetResponse;
  reload: () => void;
}) {
  const invalidate = useInvalidate();
  // What this form started from, and the version its save names.
  const [start] = useState(() => {
    const value = latest.content?.section.value as SiteSections[K] | undefined;
    return { version: latest.version, draft: spec.toDraft(value ?? fallback) };
  });
  const [draft, setDraft] = useState(start.draft);

  const save = useMutation(SiteContentService.method.save, {
    onSuccess: async () => {
      toast.success(`Saved the ${spec.name}.`);
      await Promise.all([
        invalidate(SiteContentService.method.get),
        dropCache(
          revalidateSiteContent,
          "The public site may take a moment to show the change.",
        ),
      ]);
      reload();
    },
    onError: async (error) => {
      toast.error(errorText(error));
      // Someone else saved first: fetch theirs, so the notice below shows.
      if (ConnectError.from(error).code === Code.Aborted) {
        await invalidate(SiteContentService.method.get);
      }
    },
  });

  const outdated = !save.isPending && latest.version !== start.version;
  const dirty = JSON.stringify(draft) !== JSON.stringify(start.draft);
  const problems = save.error ? violations(save.error) : [];

  return (
    <form
      className="grid gap-5"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate({
          content: { section: spec.toContent(draft) },
          expectedVersion: start.version,
        });
      }}
    >
      {outdated && (
        <div
          role="alert"
          className="border-destructive grid justify-items-start gap-3 rounded-xl border-2 p-4"
        >
          <p className="text-destructive font-semibold">
            Someone else saved this section after you opened it. Loading their
            version replaces what you typed here.
          </p>
          <Action onClick={reload}>Load their version</Action>
        </div>
      )}
      <spec.Fields draft={draft} setDraft={setDraft} />
      {problems.length > 0 && (
        <ul
          role="alert"
          className="text-destructive text-body-sm list-disc pl-5"
        >
          {problems.map((problem) => (
            <li key={problem}>{problem}</li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <Action
          type="submit"
          tone="primary"
          disabled={save.isPending || outdated}
        >
          {save.isPending ? "Saving..." : `Save ${spec.name}`}
        </Action>
        {/* Always mounted, so the words are announced when they appear. */}
        <p role="status" className="text-ink-muted text-body-sm font-medium">
          {dirty
            ? "You have unsaved changes."
            : start.version === 0
              ? "Showing the text built into the site."
              : ""}
        </p>
      </div>
    </form>
  );
}
