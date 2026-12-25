"use client";

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import {
  useEffect,
  useRef,
  useState,
  type Dispatch,
  type SetStateAction,
} from "react";
import { toast } from "sonner";

import {
  SiteContentService,
  type SiteContentSchema,
  type SiteContentServiceGetResponse,
} from "@buzz/contract/gen/buzz/v1/site_content_pb";

import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Action, SoftButton } from "~/app/portal/_components/controls";
import { QueryError } from "~/app/portal/_components/query-error";
import { Skeleton } from "~/components/ui/skeleton";
import type { SiteSection, SiteSections } from "~/lib/site-content";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, violations } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { FormFilled } from "./list-editor";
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
  if (saved.isPending) return <Skeleton className="h-40 w-full" />;
  if (!saved.data) {
    return <QueryError query={saved} className="text-body-sm" />;
  }
  return <SectionForm spec={spec} fallback={fallback} latest={saved.data} />;
}

function SectionForm<K extends SiteSection, D>({
  spec,
  fallback,
  latest,
}: {
  spec: SectionSpec<K, D>;
  fallback: SiteSections[K];
  latest: SiteContentServiceGetResponse;
}) {
  const invalidate = useInvalidate();
  const formOf = (response: SiteContentServiceGetResponse) => {
    const value = response.content?.section.value as
      SiteSections[K] | undefined;
    return {
      version: response.version,
      draft: spec.toDraft(value ?? fallback),
      builtIn: value === undefined,
    };
  };
  // What filled the form last: a saved version, or the built-in text.
  const [filled, setFilled] = useState(() => formOf(latest));
  // The live text the form is based on. A save names its version. A refetch
  // alone never resets what the officer is typing.
  const [start, setStart] = useState(filled);
  const [draft, setDraft] = useState(start.draft);
  const saveButton = useRef<HTMLButtonElement>(null);
  const load = () => {
    const next = formOf(latest);
    setFilled(next);
    setStart(next);
    setDraft(next.draft);
    // The button that was pressed goes with its notice: keep focus here.
    saveButton.current?.focus();
  };

  const previous = useMutation(SiteContentService.method.get, {
    onSuccess: (response) => {
      const next = formOf(response);
      setFilled(next);
      setDraft(next.draft);
      toast.success(
        `Loaded ${next.builtIn ? "the built-in text" : "the previous version"}. Save to put it on the site.`,
      );
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const save = useMutation(SiteContentService.method.save, {
    // The draft as it was sent: more may be typed while the save runs.
    onMutate: () => draft,
    onSuccess: async ({ version }, _request, sent) => {
      // Recorded before the section is read again, so the version that read
      // brings is not taken for another officer's. The form stays mounted: a
      // new one would drop keyboard focus and what was typed meanwhile.
      const next = { version, draft: sent, builtIn: false };
      setFilled(next);
      setStart(next);
      toast.success(`Saved the ${spec.name}.`);
      await Promise.all([
        invalidate(SiteContentService.method.get),
        dropCache(
          revalidateSiteContent,
          "The public site may take a moment to show the change.",
        ),
      ]);
    },
    onError: async (error) => {
      toast.error(errorText(error));
      // Someone else saved first: fetch theirs, so the notice below shows.
      if (ConnectError.from(error).code === Code.Aborted) {
        await invalidate(SiteContentService.method.get);
      }
    },
  });

  const outdated = !save.isPending && latest.version > start.version;
  // There is a saved row and it cannot be read: saving what is shown, changed
  // or not, is how it is replaced.
  const unreadable = start.builtIn && start.version > 0;
  const dirty = JSON.stringify(draft) !== JSON.stringify(start.draft);
  const problems = save.error ? violations(save.error) : [];

  // Closing or reloading the tab would drop what is typed.
  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  return (
    <form
      data-unsaved={dirty || undefined}
      className="grid gap-5"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate({
          content: { section: spec.toContent(draft) },
          expectedVersion: start.version,
        });
      }}
    >
      <FormFilled value={filled}>
        <spec.Fields draft={draft} setDraft={setDraft} />
      </FormFilled>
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
      {outdated && (
        <div
          role="alert"
          className="border-destructive grid justify-items-start gap-3 rounded-xl border-2 p-4"
        >
          <p className="text-destructive font-semibold">
            Someone else saved this section after you opened it. Loading their
            version replaces what you typed here.
          </p>
          <Action onClick={load}>Load their version</Action>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <SoftButton
          ref={saveButton}
          type="submit"
          className="h-auto min-h-11 px-5 py-2.5"
          disabled={save.isPending || outdated || !(dirty || unreadable)}
        >
          {save.isPending ? "Saving..." : `Save ${spec.name}`}
        </SoftButton>
        <ConfirmDialog
          title="Load the previous version?"
          body="It replaces what is in the form. Nothing changes on the site until you save."
          action="Load it"
          onConfirm={() =>
            previous.mutate({ section: spec.section, before: filled.version })
          }
        >
          <SoftButton
            type="button"
            variant="outline"
            className="h-auto min-h-11 px-5 py-2.5"
            disabled={filled.version === 0 || previous.isPending}
          >
            Load previous version
          </SoftButton>
        </ConfirmDialog>
        {/* Always mounted, so the words are announced when they appear. */}
        <p role="status" className="text-ink-muted text-body-sm font-medium">
          {dirty
            ? "You have unsaved changes."
            : start.builtIn
              ? "Showing the text built into the site."
              : ""}
        </p>
      </div>
    </form>
  );
}
