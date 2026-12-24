"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { SoftButton } from "~/app/portal/_components/controls";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

export function LeaderboardSettings() {
  const mine = useQuery(MemberService.method.leaderboardPreference, {});

  if (mine.isPending) {
    return (
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 pb-14 sm:px-6"
      >
        <span className="sr-only">Loading leaderboard setting.</span>
        <Skeleton className="h-28 w-full rounded-[1.125rem]" />
      </div>
    );
  }
  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 pb-14" />;
  }
  return <LeaderboardFields saved={mine.data.hideName} />;
}

function LeaderboardFields({ saved }: { saved: boolean }) {
  const invalidate = useInvalidate();
  const [hideName, setHideName] = useState(saved);

  const save = useMutation(MemberService.method.setLeaderboardPreference, {
    onSuccess: async (next) => {
      toast.success("Leaderboard setting saved.");
      setHideName(next.hideName);
      await invalidate(
        MemberService.method.leaderboardPreference,
        MemberService.method.leaderboard,
      );
    },
    onError: (error) => toast.error(errorText(error)),
  });

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    save.mutate({ hideName });
  }

  return (
    <div className="mx-auto w-full max-w-lg px-5 pb-14 sm:px-6">
      <h2 className="text-navy-deep border-navy-deep border-b-2 pb-2 text-xl font-extrabold tracking-tight">
        Leaderboard.
      </h2>
      <form className="mt-4 grid gap-4" onSubmit={onSubmit}>
        <label className="border-navy-deep has-[:focus-visible]:ring-navy hover:bg-dino-pale flex min-h-11 cursor-pointer gap-3 rounded-[1.125rem] border-2 p-4 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-offset-2 motion-safe:active:translate-y-px">
          <input
            type="checkbox"
            name="hideName"
            checked={hideName}
            disabled={save.isPending}
            onChange={(event) => setHideName(event.target.checked)}
            className="accent-navy mt-1 size-4 shrink-0"
          />
          <span>
            <span className="text-navy-deep block font-semibold">
              Hide my name
            </span>
            <span className="text-ink-muted text-body-sm mt-1 block">
              Other members see &quot;Anonymous member&quot; in your place. You
              keep your rank, and you still see yourself on the board.
            </span>
          </span>
        </label>
        <SoftButton
          type="submit"
          disabled={save.isPending || hideName === saved}
          className="h-12 w-full sm:w-auto"
        >
          {save.isPending ? "Saving..." : "Save leaderboard setting"}
        </SoftButton>
      </form>
    </div>
  );
}
