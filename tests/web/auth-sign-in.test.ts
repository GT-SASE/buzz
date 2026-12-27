/**
 * The `signIn` callback in packages/auth/src/config.ts. It decides before Auth.js
 * touches the database, and it sees the same Google claims whether the account
 * is already linked, brand new, linked by email or linked to a signed-in
 * session, so one rule covers every branch. Which user an account may attach to
 * is the adapter's job: tests/web/auth-link.integration.test.ts.
 */
import { describe, expect, it } from "bun:test";

import { authConfig } from "../../packages/auth/src/config";

type Params = Parameters<typeof authConfig.callbacks.signIn>[0];

function signIn(provider: string, profile?: Record<string, unknown>) {
  return authConfig.callbacks.signIn({
    user: { id: "random-uuid" },
    account: { provider, providerAccountId: "google-sub", type: "oidc" },
    profile,
  } as unknown as Params);
}

it("asks Google which account to use, so signing out can switch", () => {
  const [google] = authConfig.providers;
  expect(google?.options?.authorization).toEqual({
    params: { prompt: "select_account" },
  });
});

describe("signIn callback", () => {
  it("lets a Google profile with a verified address in", () => {
    expect(
      signIn("google", { email: "a@example.test", email_verified: true }),
    ).toBe(true);
  });

  it("takes the string 'true' too, so a string claim does not lock members out", () => {
    expect(signIn("google", { email_verified: "true" })).toBe(true);
  });

  it.each([
    ["false", { email_verified: false }],
    ["missing", {}],
    ["the string 'false'", { email_verified: "false" }],
    ["null", { email_verified: null }],
    ["no profile at all", undefined],
  ])("refuses a Google profile whose email_verified is %s", (_, profile) => {
    expect(signIn("google", profile)).toBe(false);
  });

  it("leaves other providers alone", () => {
    expect(signIn("github", {})).toBe(true);
  });
});
