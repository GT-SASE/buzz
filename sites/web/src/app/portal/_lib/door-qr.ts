import "server-only";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { toString } from "qrcode";

import { site } from "~/data/site";
import { getQueryClient, load } from "~/rpc/server";
import { CHECK_IN_QR_RENDER, checkInQrKey, checkInQrUrl } from "./check-in-qr";

/**
 * Puts the event's check-in code, and the QR drawn from it, in the QueryClient
 * that `HydrateClient` dehydrates, so the QR is in the page's first HTML. It
 * would otherwise wait for hydration, a call to Go and the `qrcode` chunk. Call
 * it for a door that shows a QR: the code admits whoever reads it, so a shut
 * door has no reason to carry it. The page that calls it stays per-request and
 * officer-only; the code is never cached or logged.
 *
 * A failure is swallowed: the browser then asks for the code itself and draws
 * the QR, as it does for a code it was not sent (a revoked one).
 */
export async function seedDoorQr(eventId: string) {
  try {
    const { code } = await load(EventService.method.presentCode, {
      id: eventId,
    });
    const url = checkInQrUrl(site.url, code);
    getQueryClient().setQueryData(
      checkInQrKey(url),
      await toString(url, CHECK_IN_QR_RENDER),
    );
  } catch {
    // Left to the browser.
  }
}
