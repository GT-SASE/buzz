import { describe, expect, it } from "bun:test";

import {
  afterSignIn,
  eventPath,
  eventRowId,
  firstParam,
  safeRedirectPath,
  signInPath,
} from "~/app/portal/_lib/paths";

describe("signInPath", () => {
  it("adds no query for the usual landing", () => {
    expect(signInPath(afterSignIn)).toBe("/portal/signin");
  });

  it("keeps any other destination", () => {
    expect(signInPath("/portal/events")).toBe(
      "/portal/signin?from=%2Fportal%2Fevents",
    );
  });

  /**
   * The event rides in the query, not a `#fragment`: a query is text the server
   * reads and redirects with, a fragment is not. Sign-in decodes `from` and
   * hands it on unchanged, so what comes out must still name the event.
   */
  it("carries one event through sign-in in the query", () => {
    const href = signInPath(eventPath("evt-1"));
    expect(href).toBe("/portal/signin?from=%2Fportal%2Fevents%3Fevent%3Devt-1");
    const from = new URL(href, "https://example.test").searchParams.get("from");
    const landing = safeRedirectPath(from ?? undefined);
    expect(landing).toBe("/portal/events?event=evt-1");
    expect(landing).not.toContain("#");
  });

  it("keeps an id with reserved characters whole", () => {
    const from = new URL(
      signInPath(eventPath("a&b=c#d")),
      "https://example.test",
    ).searchParams.get("from");
    const landing = new URL(
      safeRedirectPath(from ?? undefined),
      "https://x.test",
    );
    expect(landing.pathname).toBe("/portal/events");
    expect(landing.searchParams.get("event")).toBe("a&b=c#d");
  });

  it("names the row the portal list gives that event", () => {
    expect(eventRowId("evt-1")).toBe("event-evt-1");
  });
});

describe("safeRedirectPath", () => {
  it("keeps a same-origin path", () => {
    expect(safeRedirectPath("/portal/events")).toBe("/portal/events");
    expect(safeRedirectPath("/portal/check-in?code=SASEGT26")).toBe(
      "/portal/check-in?code=SASEGT26",
    );
  });

  it("refuses an absolute URL", () => {
    expect(safeRedirectPath("https://evil.com")).toBe("/portal");
    expect(safeRedirectPath("//evil.com")).toBe("/portal");
  });

  /**
   * The regression this function exists for. Browsers normalise a backslash to
   * a forward slash in the authority position, so `/\evil.com` is sent as a
   * relative Location, resolved as protocol-relative, and lands off-site — an
   * open redirect out of a sign-in flow, which is where one is most convincing.
   */
  it("refuses a backslash used as a second slash", () => {
    expect(safeRedirectPath("/\\evil.com")).toBe("/portal");
    expect(safeRedirectPath("/\\/evil.com")).toBe("/portal");
  });

  /**
   * The same escape, one layer deeper. Step 2 of the WHATWG URL parser DELETES
   * every ASCII tab, newline and carriage return before it parses anything, so
   * `/<TAB>/evil.com` is a path whose second character is not a slash right up
   * until the browser makes it one — and then it is protocol-relative and off
   * site. Node's own header validation permits HTAB, so the redirect really is
   * emitted rather than throwing. Every check in this function reads a fixed
   * offset, which is exactly what a deleted character defeats.
   */
  it("refuses a control character that would shift a slash into place", () => {
    expect(safeRedirectPath("/\t/evil.com")).toBe("/portal");
    expect(safeRedirectPath("/\n/evil.com")).toBe("/portal");
    expect(safeRedirectPath("/\r/evil.com")).toBe("/portal");
    expect(safeRedirectPath("/\t\\evil.com")).toBe("/portal");
    expect(safeRedirectPath("\t//evil.com")).toBe("/portal");
    // A tab anywhere at all, not just at the front: it has no business in a
    // path, and allowing it in the tail invites reasoning about where it does
    // and does not matter.
    expect(safeRedirectPath("/portal/check-in?code=A\tB")).toBe("/portal");
  });

  /**
   * `from` is followed with no click for a signed-in visitor, so a cross-site
   * link to `/portal/signin?from=/api/portal/admin/members/<id>/resume` made an
   * officer's browser fetch that route as a same-origin request, past the Go
   * backend's own `sameOrigin` guard. Only pages are a place to send someone.
   */
  it("refuses the backend routes vercel.toml rewrites away from the web app", () => {
    for (const path of [
      "/api/portal/admin/members/x/resume",
      "/api/portal/resume",
      "/api/rpc/buzz.v1.EventService/GetById",
      "/api/auth/signout",
      "/api/cron/elections",
      "/api/public/buzz.v1.PublicService/Announcement",
      "/api/backend/version",
      "/api",
      "/api/",
      "/board/photo/9f1c",
      "/page-image/1",
      "/events.ics",
      "/events.ics/",
      "/events/abc/calendar.ics",
      "/events/abc/calendar.ics/",
      "/events//calendar.ics",
      "/events/a/b/calendar.ics",
    ]) {
      expect(safeRedirectPath(path), path).toBe("/portal");
      expect(safeRedirectPath(`${path}?x=1`), `${path}?x=1`).toBe("/portal");
    }
  });

  /**
   * The browser resolves the path before it sends it, and a server may match
   * the decoded form, so the written form proves nothing.
   */
  it("refuses a backend route written another way", () => {
    for (const path of [
      // Percent-encoding of the prefix, whole or in part.
      "/%61pi/portal/resume",
      "/%61%70%69/portal/resume",
      "/api%2Fportal%2Fresume",
      "/page%2Dimage/1",
      "/events%2Eics",
      // Case.
      "/API/portal/resume",
      "/Api/portal/resume",
      "/PAGE-IMAGE/1",
      "/Events.ICS",
      "/events/abc/Calendar.ICS",
      // Dot segments, plain, encoded and with a backslash.
      "/./api/portal/resume",
      "/portal/../api/portal/resume",
      "/portal/./../api/portal/resume",
      "/portal/%2e%2e/api/portal/resume",
      "/portal/%2E%2E/api/portal/resume",
      "/portal/..\\api/portal/resume",
      "/events/abc/../../page-image/1",
      "/portal/..%2Fapi/portal/resume",
      // A decoded `?` or `#` would end the path and hide the dot segment.
      "/x%3F/..%2Fapi/portal/resume",
      "/x%23/..%2Fapi/portal/resume",
      // A second layer of encoding.
      "/%2561pi/portal/resume",
      "/portal/%252e%252e/api/portal/resume",
      "/portal/..%2fapi/portal/resume",
      // An empty segment, which a server may collapse.
      "/portal/..//api/portal/resume",
      "/api//portal/resume",
      // A malformed escape the rest of which a lenient server decodes.
      "/%61pi/portal/%E0%A4%A",
    ]) {
      expect(safeRedirectPath(path), path).toBe("/portal");
    }
  });

  it("keeps the pages, with their query", () => {
    for (const path of [
      "/portal/admin",
      "/portal/admin/members",
      "/portal/events?event=evt-1",
      "/events/abc?rsvp=1",
      "/events/abc",
      "/events/abc/card?v=1",
      "/events/month/2026-11",
      "/events",
      "/about",
      "/board",
      "/some-cms-page",
      "/",
      // A path that only reads like a backend one, and a query that does.
      "/apis",
      "/api-keys",
      "/events.ical",
      "/events/calendar.ics",
      "/portal/events?from=/api/x",
      "/portal/events?next=%2Fapi%2Fx",
      // An id with reserved characters, as `eventPagePath` encodes it.
      "/events/a%26b%3Dc",
    ]) {
      expect(safeRedirectPath(path), path).toBe(path);
    }
  });

  it("refuses anything that is not a path", () => {
    expect(safeRedirectPath(undefined)).toBe("/portal");
    expect(safeRedirectPath("")).toBe("/portal");
    expect(safeRedirectPath("portal")).toBe("/portal");
    expect(safeRedirectPath("javascript:alert(1)")).toBe("/portal");
  });

  it("takes the first entry when the key was repeated", () => {
    expect(safeRedirectPath(["/portal/events", "//evil.com"])).toBe(
      "/portal/events",
    );
    // ...and still refuses it when the first entry is the hostile one.
    expect(safeRedirectPath(["//evil.com", "/portal/events"])).toBe("/portal");
  });
});

describe("firstParam", () => {
  /**
   * Next resolves a repeated query key to an array. Typing these as `string`
   * was a lie the generated PageProps check cannot catch, and the first method
   * call on the value threw during render.
   */
  it("unwraps a repeated key", () => {
    expect(firstParam(["ABCD2345", "X"])).toBe("ABCD2345");
  });

  it("passes a single value through", () => {
    expect(firstParam("ABCD2345")).toBe("ABCD2345");
    expect(firstParam(undefined)).toBeUndefined();
  });

  it("returns undefined for an empty array rather than throwing", () => {
    expect(firstParam([])).toBeUndefined();
  });
});
