/**
 * Normalises a `from`/`code` value out of a query string.
 *
 * Next resolves a repeated key to an array — `?code=A&code=B` arrives as
 * `["A","B"]` — so anything that types these as `string` is lying, and the
 * first method call on the value throws during render. Taking the first entry
 * is the only sane reading: a duplicated parameter has no second meaning.
 */
export function firstParam(value: string | string[] | undefined) {
  if (Array.isArray(value)) return value[0];
  return value;
}

/**
 * Control characters, by code point rather than by a regex holding literal
 * control bytes — those are invisible in a diff and easy to delete by accident.
 */
function hasControlCharacter(value: string) {
  for (let index = 0; index < value.length; index++) {
    const code = value.charCodeAt(index);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/**
 * A same-origin path, or `/portal`.
 *
 * Rejecting only a leading `//` is not enough. Browsers normalise backslashes
 * to forward slashes in the authority position, so `/\evil.com` is sent as a
 * relative Location header, resolved as protocol-relative, and lands on
 * `https://evil.com` — an open redirect out of a sign-in flow, which is exactly
 * where one is most convincing. Anything whose second character is a slash of
 * either kind is therefore refused.
 */
export function safeRedirectPath(value: string | string[] | undefined) {
  const path = firstParam(value);
  if (typeof path !== "string") return "/portal";

  /**
   * Refused before anything is measured, because the checks below read fixed
   * offsets and a browser does not.
   *
   * Step 2 of the WHATWG URL parser DELETES every ASCII tab, newline and
   * carriage return from the input before parsing it. So `/<TAB>/evil.com`
   * passes all three tests below — its second character is a tab, not a slash —
   * and then becomes `//evil.com` in the browser: protocol-relative, straight
   * off site. Node's header validation permits HTAB, so nothing downstream
   * catches it either. Anything that can shift a slash into position 1 after
   * the fact has to go before position 1 means anything.
   */
  if (hasControlCharacter(path)) return "/portal";

  if (!path.startsWith("/")) return "/portal";
  if (path.startsWith("//") || path.startsWith("/\\")) return "/portal";
  return path;
}

/** Where sign-in lands with no `from`. /portal/start picks the right view. */
export const afterSignIn = "/portal/start";

/** Sign-in, returning to `from` afterwards. The usual landing needs no query. */
export function signInPath(from: string) {
  if (from === afterSignIn) return "/portal/signin";
  return `/portal/signin?from=${encodeURIComponent(from)}`;
}

/** The DOM id of one event's row in the member portal's event list. */
export function eventRowId(eventId: string) {
  return `event-${eventId}`;
}

/**
 * One event in the member portal. The id rides in the query, like
 * `checkInPath`'s code: a query string is text the server reads and redirects
 * with, so it survives sign-in. A `#event-<id>` fragment would not be trusted
 * through the OAuth round trip. The portal page reads `event` and scrolls to
 * that row.
 */
export function eventPath(eventId: string) {
  return `/portal/events?event=${encodeURIComponent(eventId)}`;
}

/** One event's public page, the one anyone can open and share. */
export function eventPagePath(eventId: string) {
  return `/events/${encodeURIComponent(eventId)}`;
}

/**
 * One event's share card. The version is the event's last edit: a link preview
 * (Discord, Slack) keeps an image by its address, so a constant one shows the
 * card of the first share forever.
 */
export function eventCardPath(eventId: string, modifiedAt: Date) {
  return `${eventPagePath(eventId)}/card?v=${modifiedAt.getTime()}`;
}

/**
 * One event's calendar file, to download and open in Apple Calendar or Outlook.
 * The Go backend serves it (vercel.toml rewrites it there), for the events the
 * public feed carries.
 */
export function eventCalendarPath(eventId: string) {
  return `${eventPagePath(eventId)}/calendar.ics`;
}

/**
 * Sign-in that lands back on the event's public page with `?rsvp=1`, where the
 * page RSVPs once. The flag rides in the query for the same reason `eventPath`'s
 * id does: a query survives the OAuth round trip and a fragment does not.
 */
export function rsvpSignInPath(eventId: string) {
  return signInPath(`${eventPagePath(eventId)}?rsvp=1`);
}

/** The month view of the public calendar, `month` as `"2026-11"`. */
export function eventMonthPath(month: string) {
  return `/events/month/${month}`;
}

/**
 * Check-in with a code in the query. QR links use `#code=` instead, but a
 * fragment does not survive the OAuth round-trip, so this is what `from`
 * carries through sign-in.
 */
export function checkInPath(code?: string) {
  return code
    ? `/portal/check-in?code=${encodeURIComponent(code)}`
    : "/portal/check-in";
}
