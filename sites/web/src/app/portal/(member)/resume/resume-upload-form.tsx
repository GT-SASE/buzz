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
import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { formatDate } from "~/app/portal/_lib/format";
import { SoftButton } from "~/app/portal/_components/controls";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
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
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 pt-5 pb-10 sm:px-6 sm:pt-10 sm:pb-14"
      >
        <span className="sr-only">Loading resume.</span>
        <Skeleton className="h-4 w-24 rounded-full" />
        <Skeleton className="mt-3 h-10 w-64" />
        <Skeleton className="mt-4 h-16 w-full rounded-[1.125rem]" />
        <Skeleton className="mt-8 h-28 w-full rounded-[1.125rem]" />
      </div>
    );
  }

  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 py-10" />;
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
    <div className="mx-auto w-full max-w-lg px-5 pt-5 pb-10 sm:px-6 sm:pt-10 sm:pb-14">
      <PageTitle
        kicker="Resume book"
        title="Upload your resume."
        body="PDF only, 2 MB or less. Officers use this for the member resume book. It is not posted on the public site."
      />

      {row && (
        <div className="border-navy-deep bg-dino-pale mt-8 rounded-[1.125rem] border-2 px-5 py-5">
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
            className="text-navy-deep decoration-gold mt-3 inline-flex min-h-11 items-center font-bold underline decoration-2 underline-offset-4"
          >
            Download the file on record
          </a>
        </div>
      )}

      <form className="mt-8 grid gap-6" onSubmit={onSubmit}>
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
            <div className="border-navy-deep mt-2 flex min-h-12 items-center gap-3 rounded-xl border-2 bg-white px-2 py-2 text-base">
              <FileInputTrigger
                id="resume-pdf"
                aria-label={file ? "Replace resume PDF" : "Choose resume PDF"}
                aria-describedby={
                  error ? "resume-file-error" : "resume-file-hint"
                }
                aria-invalid={error ? true : undefined}
                className="bg-navy-deep hover:bg-navy focus-visible:ring-navy min-h-11 shrink-0 rounded-full px-4 font-bold text-white focus-visible:ring-2 focus-visible:ring-offset-2 disabled:opacity-50 motion-safe:active:translate-y-px"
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
            PDF only, 2 MB or less.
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

        {!file && (
          <p className="text-ink-muted text-body-sm">
            Choose a PDF to enable upload.
          </p>
        )}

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
          body="It comes out of the member resume book. Upload it again any time."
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
  );
}
