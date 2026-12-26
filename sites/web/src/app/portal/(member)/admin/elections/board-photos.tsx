"use client";

import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Action } from "~/app/portal/_components/controls";
import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { revalidateBoard } from "./revalidate-board";

/**
 * Who is on the current public board, and a takedown for any headshot a
 * member uploaded. Members add their own from settings; an officer can only
 * remove one, and the removal is logged.
 */
export function BoardPhotos() {
  const invalidate = useInvalidate();
  const seats = useQuery(HeadshotService.method.seats, {});
  const remove = useMutation(HeadshotService.method.remove, {
    onSuccess: async () => {
      toast.success("Photo removed. The board shows their initials.");
      await Promise.all([
        invalidate(HeadshotService.method.seats),
        dropCache(
          revalidateBoard,
          "The public board may take a moment to update.",
        ),
      ]);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (!seats.data || seats.data.seats.length === 0) return null;

  return (
    <section className="mt-10">
      <h2 className={sectionTitle}>Public board photos</h2>
      <ul className={cn(ruledList, "mt-3")}>
        {seats.data.seats.map((seat) => (
          <li
            key={`${seat.userId}-${seat.role}`}
            className="flex flex-wrap items-center justify-between gap-2 py-3"
          >
            <span className="min-w-0">
              <span className="text-navy-deep font-semibold">{seat.name}</span>
              <span className="text-ink-muted text-body-sm block">
                {seat.role}
                {seat.hasPhoto ? "" : ", no photo"}
              </span>
            </span>
            {seat.hasPhoto && (
              <ConfirmDialog
                title={`Remove ${seat.name}'s photo?`}
                body="The public board shows their initials until they upload another."
                action="Remove photo"
                danger
                onConfirm={() => remove.mutate({ userId: seat.userId })}
              >
                <Action tone="danger" disabled={remove.isPending}>
                  Remove photo
                </Action>
              </ConfirmDialog>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
