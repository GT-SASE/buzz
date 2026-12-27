"use client";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { skipToken } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { ChangedElsewhere } from "~/app/portal/_components/changed-elsewhere";
import { QueryError } from "~/app/portal/_components/query-error";
import { Action, Field, inputClass } from "~/app/portal/_components/controls";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { useServerDraft } from "~/app/portal/_lib/use-server-draft";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, isConflict, isOffline } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { toPage, type Page } from "~/rpc/page";
import { pageSlugProblem, slugFromTitle } from "~/lib/page-slug";
import { IMAGE_MAX_UPLOAD_MB } from "~/lib/upload-limit";
import { PageHistory } from "./page-history";
import { revalidatePages } from "./revalidate-pages";
import { PAGE_IMAGE_TYPES, uploadPageImage } from "./upload-page-image";

const Markdown = lazy(() =>
  import("~/components/site/markdown").then((m) => ({ default: m.Markdown })),
);

type Draft = {
  title: string;
  slug: string;
  description: string;
  body: string;
};

const blank: Draft = { title: "", slug: "", description: "", body: "" };

const STALE = "The public site may take a moment to update.";

/** A draft as Go stores it: parseText in rpc/page trims these two only. */
const stored = (draft: Draft): Draft => ({
  ...draft,
  title: draft.title.trim(),
  description: draft.description.trim(),
});

export function PageEditor({ pageId }: { pageId?: string }) {
  const existing = useQuery(
    PageService.method.byId,
    pageId === undefined ? skipToken : { id: pageId },
    { select: toPage },
  );

  if (pageId === undefined) return <PageForm saved={null} />;
  if (existing.isPending) return <Skeleton className="h-96 w-full rounded" />;
  // Only before the first answer: a failed refetch must not drop what is typed.
  if (!existing.data) {
    return <QueryError query={existing} className="text-body-sm" />;
  }
  return <PageForm key={pageId} saved={existing.data} />;
}

function PageForm({ saved }: { saved: Page | null }) {
  const router = useRouter();
  const invalidate = useInvalidate();
  // What the server holds as this page's draft.
  const latest: Draft = saved
    ? {
        title: saved.draft.title,
        slug: saved.draft.slug,
        description: saved.draft.description,
        body: saved.draft.body,
      }
    : blank;
  const slugEdited = useRef(saved !== null);
  // The page `create` made on a new form. A retry after a failed publish saves
  // this page; it must not create a second one, which Go refuses as a taken URL.
  const createdId = useRef<string>(undefined);
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);

  const refresh = (slugs: string[] = []) =>
    Promise.all([
      ...(slugs.length > 0
        ? [dropCache(() => revalidatePages(slugs), STALE)]
        : []),
      invalidate(
        PageService.method.list,
        PageService.method.byId,
        PageService.method.versions,
      ),
    ]);

  const fail = (error: unknown) => toast.error(errorText(error));

  // `submit` shows the error of these three.
  const create = useMutation(PageService.method.create);
  const saveDraft = useMutation(PageService.method.saveDraft);
  const publish = useMutation(PageService.method.publish);
  const unpublish = useMutation(PageService.method.unpublish, {
    onSuccess: async ({ revalidate }) => {
      toast.success("Page taken down. It is a draft again.");
      await refresh(revalidate);
    },
    onError: fail,
  });
  const remove = useMutation(PageService.method.delete, {
    onSuccess: async ({ revalidate }) => {
      toast.success("Page deleted.");
      await Promise.all([
        dropCache(() => revalidatePages(revalidate), STALE),
        invalidate(PageService.method.list),
      ]);
      router.replace("/portal/admin/pages");
    },
    onError: fail,
  });

  const busy =
    create.isPending ||
    saveDraft.isPending ||
    publish.isPending ||
    unpublish.isPending;

  const {
    draft,
    setDraft,
    dirty,
    changed,
    revision,
    markSent,
    markSaved,
    load,
  } = useServerDraft(
    latest,
    // An image goes in where the cursor was, so the text must not change under it.
    busy || uploading,
    stored,
    saved?.draft.revision,
  );

  const set = <K extends keyof Draft>(key: K, value: Draft[K]) =>
    setDraft((current) => ({ ...current, [key]: value }));

  const problem = draft.slug === "" ? null : pageSlugProblem(draft.slug);
  const invalid =
    draft.title.trim() === "" || pageSlugProblem(draft.slug) !== null;

  // Closing or reloading the tab would drop what is typed.
  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const fields = () => ({
    slug: draft.slug,
    title: draft.title.trim(),
    description: draft.description,
    body: draft.body,
  });

  /** Save the text, and publish it when asked. A new page is created first. */
  const submit = async (andPublish: boolean) => {
    if (invalid) return;
    try {
      let id = saved?.id ?? createdId.current;
      let published: { slug: string; revalidate: string[] } | undefined;
      let next = "";
      markSent(draft);
      if (id) {
        const answer = await saveDraft.mutateAsync({
          id,
          ...fields(),
          expectedRevision: revision,
        });
        next = answer.revision;
      } else {
        const created = await create.mutateAsync(fields());
        id = createdId.current = created.id;
        next = created.revision;
      }
      markSaved(draft, next);
      if (andPublish) {
        published = await publish.mutateAsync({ id });
        toast.success(`Published at /${published.slug}.`);
      } else {
        toast.success("Draft saved. The public page is unchanged.");
      }
      await refresh(published?.revalidate);
      if (!saved) router.replace(`/portal/admin/pages/${id}`);
    } catch (error) {
      fail(error);
      // Someone else's version, for the notice, or this one when only the
      // answer was lost.
      if (isConflict(error) || isOffline(error)) {
        await invalidate(PageService.method.byId);
      }
    }
  };

  const upload = async (file: File) => {
    setUploading(true);
    try {
      const result = await uploadPageImage(file);
      if ("error" in result) {
        toast.error(result.error);
        return;
      }
      const alt = file.name.replace(/\.[^.]+$/, "").replace(/[[\]]/g, "");
      const markdown = `![${alt}](${result.url})`;
      const area = bodyRef.current;
      const start = area?.selectionStart ?? draft.body.length;
      const end = area?.selectionEnd ?? draft.body.length;
      setDraft((current) => {
        // An image is a block: keep it on its own paragraph.
        const before = current.body.slice(0, start);
        const after = current.body.slice(end);
        const lead = before && !before.endsWith("\n\n") ? "\n\n" : "";
        const trail = after && !after.startsWith("\n\n") ? "\n\n" : "";
        return {
          ...current,
          body: `${before}${lead}${markdown}${trail}${after}`,
        };
      });
      toast.success("Image added. Edit its description in the text.");
    } finally {
      setUploading(false);
      if (fileRef.current) fileRef.current.value = "";
    }
  };

  const status = !saved
    ? "New page. Not on the public site."
    : saved.published
      ? saved.hasDraft
        ? `Live at /${saved.liveSlug}, with unpublished changes.`
        : `Live at /${saved.liveSlug}.`
      : "Draft. Not on the public site.";

  return (
    <div className="grid gap-10">
      <form
        className="grid gap-8 lg:grid-cols-2"
        onSubmit={(event) => {
          event.preventDefault();
          void submit(false);
        }}
      >
        <div className="grid content-start gap-5">
          <p
            className="text-navy-deep text-body-sm font-semibold"
            data-testid="page-status"
          >
            {status}
          </p>
          {changed && (
            <ChangedElsewhere what="this page" refused onLoad={load} />
          )}
          <Field label="Title" htmlFor="page-title">
            <input
              id="page-title"
              required
              maxLength={200}
              value={draft.title}
              onChange={(event) => {
                const title = event.target.value;
                setDraft((current) => ({
                  ...current,
                  title,
                  slug: slugEdited.current
                    ? current.slug
                    : slugFromTitle(title),
                }));
              }}
              className={inputClass}
            />
          </Field>
          {/* A problem is its own red line rather than the grey hint, so it
              reads as a refusal; with no hint, Field leaves the input's own
              aria-describedby alone, and that points at the line. */}
          <Field
            label="URL"
            htmlFor="page-slug"
            hint={
              problem
                ? undefined
                : saved?.published && draft.slug !== saved.liveSlug
                  ? `Moves from /${saved.liveSlug} to /${draft.slug} when you publish; the old address redirects.`
                  : `Published at /${draft.slug || "your-url"}`
            }
          >
            <input
              id="page-slug"
              required
              value={draft.slug}
              aria-invalid={problem !== null}
              aria-describedby={problem ? "page-slug-problem" : undefined}
              onChange={(event) => {
                slugEdited.current = true;
                set("slug", event.target.value);
              }}
              className={cn(inputClass, problem && "border-destructive")}
            />
          </Field>
          {problem && (
            <p
              id="page-slug-problem"
              className="text-destructive text-body-sm -mt-3.5"
            >
              {problem}
            </p>
          )}
          <Field
            label="Description"
            htmlFor="page-description"
            hint="Shown under the title and in link previews."
          >
            <input
              id="page-description"
              maxLength={300}
              value={draft.description}
              onChange={(event) => set("description", event.target.value)}
              className={inputClass}
            />
          </Field>
          <Field
            label="Body (Markdown)"
            htmlFor="page-body"
            hint="No raw HTML."
          >
            <textarea
              id="page-body"
              ref={bodyRef}
              rows={18}
              maxLength={100_000}
              value={draft.body}
              onChange={(event) => set("body", event.target.value)}
              className={cn(inputClass, "font-mono text-base lg:text-sm")}
            />
          </Field>
          <div className="flex flex-wrap items-center gap-3">
            <input
              ref={fileRef}
              id="page-image-file"
              type="file"
              accept={PAGE_IMAGE_TYPES}
              aria-label="Image file"
              className="sr-only"
              onChange={(event) => {
                const file = event.target.files?.[0];
                if (file) void upload(file);
              }}
            />
            <Action
              type="button"
              disabled={uploading}
              onClick={() => fileRef.current?.click()}
            >
              {uploading ? "Uploading..." : "Insert image"}
            </Action>
            <span className="text-ink-muted text-body-sm">
              JPEG, PNG or WebP up to {IMAGE_MAX_UPLOAD_MB} MB.
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <Action type="submit" disabled={busy || invalid}>
              {saveDraft.isPending || create.isPending
                ? "Saving..."
                : "Save draft"}
            </Action>
            <Action
              type="button"
              tone="primary"
              disabled={busy || invalid}
              onClick={() => void submit(true)}
            >
              {publish.isPending ? "Publishing..." : "Publish"}
            </Action>
            {saved?.published && (
              <>
                <Action asChild>
                  <Link href={`/${saved.liveSlug}`} target="_blank">
                    View live page
                  </Link>
                </Action>
                <ConfirmDialog
                  title="Take this page down?"
                  body={`/${saved.liveSlug} stops working. The text and history stay.`}
                  action="Take down"
                  onConfirm={() => unpublish.mutate({ id: saved.id })}
                >
                  <Action disabled={busy || dirty}>Unpublish</Action>
                </ConfirmDialog>
                {dirty && (
                  <span className="text-ink-muted text-body-sm">
                    Save first to unpublish.
                  </span>
                )}
              </>
            )}
            {saved && (
              <ConfirmDialog
                danger
                title="Delete this page?"
                body={
                  saved.published
                    ? `/${saved.liveSlug} will stop working, and its history and redirects are deleted. This cannot be undone.`
                    : "Its text, history and redirects are deleted. This cannot be undone."
                }
                action="Delete page"
                onConfirm={() => remove.mutate({ id: saved.id })}
              >
                <Action tone="danger" disabled={remove.isPending}>
                  Delete
                </Action>
              </ConfirmDialog>
            )}
          </div>
          {/* Always mounted, so the words are announced when they appear. Says
              why Save and Publish are held before it says anything else. */}
          <p role="status" className="text-ink-muted text-body-sm font-medium">
            {draft.title.trim() === ""
              ? "Add a title to save or publish."
              : draft.slug === ""
                ? "Add a URL to save or publish."
                : dirty
                  ? "You have unsaved changes."
                  : ""}
          </p>
        </div>

        <section aria-label="Preview" className="min-w-0">
          <p className="text-body-sm text-navy-deep font-bold">Preview</p>
          <div className="border-sand mt-2 rounded border p-6">
            <h2 className="text-navy-deep text-h2 font-extrabold tracking-tight text-balance">
              {draft.title || "Untitled"}
            </h2>
            {draft.description && (
              <p className="text-lead text-ink-muted mt-3">
                {draft.description}
              </p>
            )}
            {draft.body === "" ? (
              <div className="mt-8" />
            ) : (
              <Suspense fallback={<div className="mt-8" />}>
                <Markdown className="mt-8">{draft.body}</Markdown>
              </Suspense>
            )}
          </div>
        </section>
      </form>

      {saved && <PageHistory pageId={saved.id} unsaved={dirty || uploading} />}
    </div>
  );
}
