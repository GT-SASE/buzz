import { describe, expect, it } from "bun:test";

import { SIGN_IN_FAILED } from "../../packages/auth/src/sign-in-failed";
import { GET } from "../../sites/web/src/app/portal/signin/failed/route";

const SITE = "https://chapter.example.edu";
const SECURE = "__Secure-authjs.callback-url";

function land(
  cookie?: [string, string],
  query = "?error=OAuthCallbackError",
  before = "",
) {
  const headers = new Headers();
  if (cookie)
    headers.set(
      "cookie",
      `${before}${cookie[0]}=${encodeURIComponent(cookie[1])}`,
    );
  const response = GET(
    new Request(`${SITE}${SIGN_IN_FAILED}${query}`, { headers }),
  );
  const url = new URL(response.headers.get("Location") ?? "");
  return {
    page: url.origin + url.pathname,
    from: url.searchParams.get("from"),
    error: url.searchParams.get("error"),
  };
}

describe("a sign-in that did not finish", () => {
  it.each([SECURE, "authjs.callback-url"])(
    "goes back to sign-in with the check-in code, from %s",
    (name) => {
      expect(land([name, `${SITE}/portal/check-in?code=ABC123`])).toEqual({
        page: `${SITE}/portal/signin`,
        from: "/portal/check-in?code=ABC123",
        error: "OAuthCallbackError",
      });
    },
  );

  it("is not misled by an older cookie of the other name", () => {
    const old = `authjs.callback-url=${encodeURIComponent(`${SITE}/events`)}; `;
    expect(land([SECURE, `${SITE}/events/e1?rsvp=1`], "", old).from).toBe(
      "/events/e1?rsvp=1",
    );
  });

  it("keeps the event of an RSVP", () => {
    expect(land([SECURE, `${SITE}/events/e1?rsvp=1`]).from).toBe(
      "/events/e1?rsvp=1",
    );
  });

  it("goes to plain sign-in when nothing says where it was headed", () => {
    for (const cookie of [
      undefined,
      [SECURE, SITE],
      [SECURE, `${SITE}${SIGN_IN_FAILED}`],
    ] as const) {
      expect(land(cookie as [string, string] | undefined)).toEqual({
        page: `${SITE}/portal/signin`,
        from: null,
        error: "OAuthCallbackError",
      });
    }
    expect(land(undefined, "").error).toBeNull();
  });

  it("never leaves the site or lands on an API route", () => {
    for (const value of [
      "https://attacker.example/portal?x=1",
      "//attacker.example/portal",
      `${SITE}/api/auth/signout`,
      `${SITE}//attacker.example`,
    ]) {
      const { page, from } = land([SECURE, value]);
      expect(page).toBe(`${SITE}/portal/signin`);
      expect(from).toStartWith("/portal");
    }
  });
});
