"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { FileInput, FileInputTrigger } from "@ui-sdk/react/file-input";
import { toast } from "sonner";

import {
  ResumeService,
  type ResumeServiceMineResponse,
} from "@buzz/contract/gen/buzz/v1/resume_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
import { page, panel } from "~/app/portal/_components/styles";
import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { formatDate } from "~/app/portal/_lib/format";
import { SoftButton } from "~/app/portal/_components/controls";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { OFFLINE } from "~/lib/rsvp-client";
import { cn } from "~/lib/utils";
import { errorText, isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { resumeView, type ResumeView } from "~/rpc/shapes-a";

/** What the file picker refuses over. Go enforces it, `resume.MaxBytes`, and a Go test holds the two equal. */
const RESUME_MAX_BYTES = 2 * 1024 * 1024;

const selectResume = (message: ResumeServiceMineResponse) =>
  resumeView(message.resume);

export function ResumeUploadForm() {
  const mine = useQuery(
    ResumeService.method.mine,
    {},
    { select: selectResume },
  );

  if (mine.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className={page}>
        <span className="sr-only">Loading resume.</span>
        <div aria-hidden="true" className="max-w-xl">
          <Skeleton className="h-9 w-40 rounded lg:h-12" />
          <Skeleton className="mt-6 h-24 w-full rounded" />
          <Skeleton className="mt-6 h-14 w-full rounded" />
        </div>
      </div>
    );
  }

  if (mine.data === undefined || isRefused(mine.error)) {
    return <QueryError query={mine} className={page} />;
  }

  return <ResumeFields row={mine.data} />;
}

function ResumeFields({ row }: { row: ResumeView | null }) {
  const invalidate = useInvalidate();
  const [file, setFile] = useState<File | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const remove = useMutation(ResumeService.method.remove, {
    onSuccess: async () => {
      toast.success("Resume removed.");
      setFile(null);
      await invalidate(ResumeService.method.mine);
    },
    onError: (err) => toast.error(errorText(err)),
  });

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!file) {
      setError("Choose a PDF to upload.");
      return;
    }

    setBusy(true);
    setError(null);
    try {
      const body = new FormData();
      body.append("file", file);
      const response = await fetch("/api/portal/resume", {
        method: "POST",
        body,
      }).catch(() => {
        // The browser's own words are "Load failed" or "Failed to fetch".
        throw new Error(OFFLINE);
      });
      if (!response.ok) {
        const payload = (await response.json().catch(() => null)) as {
          error?: string;
        } | null;
        throw new Error(payload?.error ?? "Could not upload that resume.");
      }
      toast.success("Resume saved.");
      setFile(null);
      await invalidate(ResumeService.method.mine);
    } catch (err) {
      const message =
        err instanceof Error ? err.message : "Could not upload that resume.";
      setError(message);
      toast.error(message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className={page}>
      <PageTitle title="Resume" />
      <div className="max-w-xl">
        <p className="text-ink-muted text-body-sm mt-2">
          For the member resume book. Not on the public site.
        </p>

        {row && (
          <div className={cn(panel, "mt-6 p-4")}>
            <p className="text-navy-deep font-extrabold break-words">
              {row.fileName}
            </p>
            <p className="text-ink-muted text-body-sm mt-2">
              {row.byteSize < 1024
                ? `${row.byteSize} B`
                : `${(row.byteSize / 1024).toFixed(0)} KB`}{" "}
              · uploaded {formatDate(row.uploadedAt)}
            </p>
            {/* react-doctor-disable-next-line react-doctor/nextjs-no-a-element -- file download from a route handler, not a page */}
            <a
              href="/api/portal/resume"
              className="text-navy-deep mt-2 inline-flex min-h-11 items-center font-bold underline underline-offset-4"
            >
              Download
            </a>
          </div>
        )}

        <form className="mt-6 grid gap-5" onSubmit={onSubmit}>
          <div>
            <Label htmlFor="resume-pdf">PDF</Label>
            <FileInput
              accept={["application/pdf", ".pdf"]}
              maxSize={RESUME_MAX_BYTES}
              disabled={busy}
              value={file ? [file] : []}
              onValueChange={(value) => {
                setFile(value[0] ?? null);
                setError(null);
              }}
              onReject={() =>
                setError("That file must be a PDF of 2 MB or less.")
              }
            >
              <div className="border-navy-deep mt-2 flex min-h-12 items-center gap-3 rounded border-2 bg-white px-2 py-2 text-base">
                <FileInputTrigger
                  id="resume-pdf"
                  // The name starts with the words on the button.
                  aria-label={
                    file
                      ? "Replace file, resume PDF"
                      : "Choose File, resume PDF"
                  }
                  aria-describedby={
                    error ? "resume-file-error" : "resume-file-hint"
                  }
                  aria-invalid={error ? true : undefined}
                  className="bg-navy hover:bg-navy-deep focus-visible:ring-navy min-h-11 shrink-0 rounded px-4 font-extrabold text-white focus-visible:ring-2 focus-visible:ring-offset-2 disabled:opacity-50 motion-safe:active:translate-y-px"
                >
                  {file ? "Replace file" : "Choose File"}
                </FileInputTrigger>
                <span className="text-ink-muted min-w-0 truncate">
                  {file?.name ?? "No file chosen"}
                </span>
              </div>
            </FileInput>
            <p
              id="resume-file-hint"
              className="text-ink-muted text-body-sm mt-1.5"
            >
              PDF, 2 MB or less.
            </p>
            {error && (
              <p
                id="resume-file-error"
                role="alert"
                className="text-destructive text-body-sm mt-1.5"
              >
                {error}
              </p>
            )}
          </div>

          <SoftButton
            type="submit"
            disabled={busy || !file}
            className="h-12 w-full sm:w-auto"
          >
            {busy ? "Saving..." : row ? "Replace resume" : "Upload resume"}
          </SoftButton>
        </form>

        {row && (
          <ConfirmDialog
            title="Remove your resume?"
            body="It comes out of the member resume book."
            action="Remove"
            danger
            onConfirm={() => remove.mutate({})}
          >
            <SoftButton
              type="button"
              variant="ghost"
              disabled={remove.isPending}
              className="text-ink-muted mt-4 h-11 px-0"
            >
              {remove.isPending ? "Removing..." : "Remove resume"}
            </SoftButton>
          </ConfirmDialog>
        )}
      </div>
    </div>
  );
}
