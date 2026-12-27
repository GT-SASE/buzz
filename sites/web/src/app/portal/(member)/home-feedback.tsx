"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { SoftButton } from "~/app/portal/_components/controls";
import { Label } from "~/components/ui/label";
import { Textarea } from "~/components/ui/textarea";
import { errorText } from "~/rpc/errors";
import { eventToRate } from "~/rpc/events";
import { useInvalidate } from "~/rpc/invalidate";

const RATINGS = [1, 2, 3, 4, 5];

/** Sending removes the form and its button, so focus goes to the page instead. */
function keepFocus(form: HTMLFormElement) {
  return () => {
    if (form.contains(document.activeElement))
      document.getElementById("content")?.focus({ preventScroll: true });
  };
}

function FeedbackForm({ eventId, title }: { eventId: string; title: string }) {
  const invalidate = useInvalidate();
  const [rating, setRating] = useState(0);
  const [comment, setComment] = useState("");
  const send = useMutation(EventService.method.submitFeedback, {
    onSuccess: async () => {
      toast.success("Feedback sent.");
      await invalidate(EventService.method.pendingFeedback);
    },
  });

  return (
    <form
      ref={keepFocus}
      aria-labelledby="feedback-title"
      className="border-sand grid gap-3 border-y py-4"
      onSubmit={(event) => {
        event.preventDefault();
        if (rating === 0 || send.isPending) return;
        send.mutate({ eventId, rating, comment });
      }}
    >
      <div>
        <h2 id="feedback-title" className="text-navy-deep font-extrabold">
          Rate this event
        </h2>
        <p className="text-ink-muted break-words">{title}</p>
      </div>
      <fieldset>
        <legend className="sr-only">Rating</legend>
        <div className="grid grid-cols-5 gap-2">
          {RATINGS.map((value) => (
            <label
              key={value}
              className="border-navy text-navy has-[:checked]:bg-navy has-[:focus-visible]:outline-navy-deep relative flex min-h-11 cursor-pointer items-center justify-center rounded border-2 font-extrabold tabular-nums has-[:checked]:text-white has-[:focus-visible]:outline-[3px] has-[:focus-visible]:outline-offset-2"
            >
              <input
                type="radio"
                name="rating"
                value={value}
                checked={rating === value}
                onChange={() => setRating(value)}
                className="sr-only"
              />
              {value}
            </label>
          ))}
        </div>
      </fieldset>
      <div>
        <Label htmlFor="feedback-comment">Comment (optional)</Label>
        <Textarea
          id="feedback-comment"
          value={comment}
          onChange={(event) => setComment(event.target.value)}
          maxLength={500}
          rows={2}
          className="mt-2 text-base"
        />
      </div>
      {send.error && (
        <p role="alert" className="text-destructive text-sm font-bold">
          {errorText(send.error)}
        </p>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-ink-muted text-sm">Officers see no names</p>
        <SoftButton
          type="submit"
          variant="outline"
          disabled={rating === 0 || send.isPending}
          className="border-navy text-navy h-auto min-h-11 px-6"
        >
          {send.isPending ? "Sending..." : "Send"}
        </SoftButton>
      </div>
    </form>
  );
}

/** The newest event the member can still rate. Nothing when there is none. */
export function HomeFeedback() {
  const { data: event } = useQuery(
    EventService.method.pendingFeedback,
    {},
    { select: eventToRate },
  );
  // Keyed, so the next event starts with an empty form.
  return event ? (
    <FeedbackForm key={event.id} eventId={event.id} title={event.title} />
  ) : null;
}
