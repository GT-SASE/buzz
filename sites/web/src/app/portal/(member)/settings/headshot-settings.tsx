"use client";

import { useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { FileInput, FileInputTrigger } from "@ui-sdk/react/file-input";
import { toast } from "sonner";

import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { sectionTitle } from "~/app/portal/_components/styles";
import { InitialDisc } from "~/components/site/brand";
import { SoftButton } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { dropCache } from "~/rpc/drop-cache";
import { isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { refreshBoard } from "./refresh-board";
import {
  IMAGE_MAX_UPLOAD_BYTES,
  IMAGE_MAX_UPLOAD_MB,
  IMAGE_TOO_LARGE,
  uploadFailure,
} from "~/lib/upload-limit";

const ACCEPT = ["image/jpeg", "image/png", "image/webp"];

/**
 * Shown only to members on the current board: the public board page shows
 * the photo they upload here, cropped to a square, or their initials until
 * they do. Account avatars are never shown there.
 */
export function HeadshotSettings({ name }: { name: string }) {
  const invalidate = useInvalidate();
  const mine = useQuery(HeadshotService.method.mine, {});
  const [file, setFile] = useState<File | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (mine.isPending) {
    return (
      <div aria-busy="true" aria-live="polite">
        <span className="sr-only">Loading board photo.</span>
        <Skeleton className="h-28 w-full rounded" />
      </div>
    );
  }
  if (mine.data === undefined || isRefused(mine.error)) {
    return <QueryError query={mine} />;
  }
  if (mine.data.roles.length === 0) return null;
  const { photo } = mine.data;

  async function send(method: "POST" | "DELETE", body?: FormData) {
    setBusy(true);
    setError(null);
    try {
      const response = await fetch("/api/portal/headshot", { method, body });
      if (!response.ok) {
        const message = await uploadFailure(
          response,
          "That did not work. Try again.",
        );
        setError(message);
        toast.error(message);
        return;
      }
      toast.success(method === "POST" ? "Photo saved." : "Photo removed.");
      setFile(null);
      await Promise.all([
        dropCache(
          refreshBoard,
          "The public board may take a moment to update.",
        ),
        invalidate(HeadshotService.method.mine),
      ]);
    } catch {
      const message = "Could not reach the server. Try again.";
      setError(message);
      toast.error(message);
    } finally {
      setBusy(false);
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!file) {
      const message = "Choose an image first.";
      setError(message);
      toast.error(message);
      return;
    }
    const body = new FormData();
    body.set("file", file);
    void send("POST", body);
  }

  return (
    <div className="mb-6 sm:mb-0">
      <h2 className={sectionTitle}>Board photo</h2>
      <p className="text-ink-muted text-body-sm mt-2">
        Shown on the public board page, cropped to a square. JPEG, PNG or WebP,
        up to {IMAGE_MAX_UPLOAD_MB} MB.
      </p>
      <div className="mt-4 flex items-center gap-4">
        <InitialDisc
          label={name}
          photo={photo ?? undefined}
          className="size-20 text-2xl"
        />
        <form
          className="grid min-w-0 flex-1 grid-cols-1 gap-3"
          onSubmit={onSubmit}
        >
          <FileInput
            accept={ACCEPT}
            maxSize={IMAGE_MAX_UPLOAD_BYTES}
            disabled={busy}
            value={file ? [file] : []}
            onValueChange={(value) => {
              setFile(value[0] ?? null);
              setError(null);
            }}
            onReject={(rejected) => {
              const message = rejected.some(({ reasons }) =>
                reasons.includes("file-too-large"),
              )
                ? IMAGE_TOO_LARGE
                : `Use a JPEG, PNG or WebP image up to ${IMAGE_MAX_UPLOAD_MB} MB.`;
              setError(message);
              toast.error(message);
            }}
          >
            <div className="flex min-w-0 items-center gap-3">
              <FileInputTrigger
                id="board-photo"
                aria-label={
                  file
                    ? "Replace file, board photo"
                    : "Choose File, board photo"
                }
                aria-describedby={error ? "board-photo-error" : undefined}
                aria-invalid={error ? true : undefined}
                className="border-navy text-navy hover:bg-dino-pale focus-visible:ring-navy min-h-11 shrink-0 rounded border-2 bg-white px-4 font-extrabold focus-visible:ring-2 focus-visible:ring-offset-2 disabled:opacity-50 motion-safe:active:translate-y-px"
              >
                {file ? "Replace file" : "Choose File"}
              </FileInputTrigger>
              <span className="text-body-sm min-w-0 truncate">
                {file?.name ?? "No file chosen"}
              </span>
            </div>
          </FileInput>
          {error && (
            <p
              id="board-photo-error"
              role="alert"
              className="text-destructive text-body-sm"
            >
              {error}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <SoftButton
              type="submit"
              disabled={busy}
              className="min-h-11 w-full sm:w-auto"
            >
              {busy ? "Saving..." : photo ? "Replace photo" : "Upload photo"}
            </SoftButton>
            {photo && (
              <SoftButton
                type="button"
                variant="outline"
                disabled={busy}
                className="min-h-11 w-full sm:w-auto"
                onClick={() => void send("DELETE")}
              >
                Remove photo
              </SoftButton>
            )}
          </div>
        </form>
      </div>
    </div>
  );
}
