"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useMutation } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

/** A row's RSVP and cancel, with their toasts. The events page and home share it. */
export function useRsvp() {
  const invalidate = useInvalidate();
  const refresh = () =>
    invalidate(EventService.method.upcoming, EventService.method.home);
  const rsvp = useMutation(EventService.method.rsvp, {
    onSuccess: async (result) => {
      if (result.waitlisted) {
        toast.success(
          `You're on the waitlist, number ${result.waitlistPosition}. We'll email you if a seat opens.`,
        );
      } else {
        toast.success(
          result.invited
            ? "RSVP saved. Calendar invite sent."
            : "RSVP saved. Add it to your calendar below.",
        );
      }
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const cancel = useMutation(EventService.method.cancelRsvp, {
    onSuccess: async (result) => {
      toast.success(
        result.uninvited
          ? "RSVP cancelled and taken off your calendar."
          : "RSVP cancelled.",
      );
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return { rsvp, cancel, busy: rsvp.isPending || cancel.isPending };
}
