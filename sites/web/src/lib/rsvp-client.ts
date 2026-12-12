/**
 * Plain `fetch` calls to the endpoints the public event pages need after they
 * paint: is this visitor signed in, which of these events have they RSVPed to,
 * and RSVP or cancel. They go to the same Connect methods the portal uses, through
 * the browser's proxy at `/api/rpc`, so the rate limit and the "already started"
 * rule are the server's, not copied here.
 *
 * Not the Connect React client: that and react-query would put most of the
 * portal's data layer into every public page. The wire format is Connect's unary
 * JSON: a POST of the request message, and the response message back, whose
 * fields are camelCase and are left out when they hold the zero value (an empty
 * list, `false`, no place in line). An error is `{ code, message }` with a
 * non-2xx status. Every value here is a plain string, boolean, number or array of
 * those, so no library is needed to read it. tests/web/public-bundle.test.ts
 * keeps this file's imports empty.
 */

const SERVICE = "/api/rpc/buzz.v1.EventService";

/** The visitor could not reach the server; `errorText` says the same for the portal. */
export const OFFLINE = "Could not reach the server. Try again.";
const SESSION_ENDED = "Your sign-in expired. Sign in again to RSVP.";

/** A message fit to show the visitor, from the server or from this file. */
export class RsvpRequestError extends Error {}

type Failure = { code?: string; message?: string };

async function call<T>(method: string, request: object): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`${SERVICE}/${method}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(request),
    });
  } catch {
    throw new RsvpRequestError(OFFLINE);
  }
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    throw new RsvpRequestError(OFFLINE);
  }
  if (!response.ok) {
    const failure = (body ?? {}) as Failure;
    // The bare code is not a sentence; say what happened.
    if (failure.code === "unauthenticated") {
      throw new RsvpRequestError(SESSION_ENDED);
    }
    throw new RsvpRequestError(failure.message ?? OFFLINE);
  }
  return (body ?? {}) as T;
}

/**
 * Whether there is a session. Anything but a clear yes is "no": a visitor who
 * is wrongly shown the sign-in link just signs in again, and the sign-in page
 * sends someone already signed in straight back.
 */
export async function fetchSignedIn() {
  try {
    const response = await fetch("/api/auth/session");
    if (!response.ok) return false;
    const session = (await response.json()) as { user?: unknown } | null;
    return Boolean(session?.user);
  } catch {
    return false;
  }
}

/**
 * Of the events asked about: the ones this member has RSVPed to, the ones they
 * are waiting on (with their place in line) and the ones with no seat left.
 */
export type RsvpState = {
  going: string[];
  waitlisted: { eventId: string; position: number }[];
  full: string[];
};

export async function fetchRsvpState(eventIds: string[]): Promise<RsvpState> {
  const answer = await call<Partial<RsvpState>>("RsvpState", { eventIds });
  return {
    going: answer.going ?? [],
    waitlisted: answer.waitlisted ?? [],
    full: answer.full ?? [],
  };
}

export async function sendRsvp(eventId: string) {
  const answer = await call<{
    invited?: boolean;
    waitlisted?: boolean;
    waitlistPosition?: number;
  }>("Rsvp", { eventId });
  return {
    invited: answer.invited ?? false,
    waitlisted: answer.waitlisted ?? false,
    waitlistPosition: answer.waitlistPosition ?? null,
  };
}

export async function sendCancel(eventId: string) {
  const answer = await call<{ uninvited?: boolean }>("CancelRsvp", {
    eventId,
  });
  return { uninvited: answer.uninvited ?? false };
}
