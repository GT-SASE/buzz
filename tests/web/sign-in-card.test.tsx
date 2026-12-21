import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, mock } from "bun:test";

mock.module("~/app/portal/_components/auth-actions", () => ({
  signInWithGoogle: async () => undefined,
}));

const { SignInView } =
  await import("../../sites/web/src/app/portal/signin/sign-in-card");

afterEach(cleanup);

describe("the sign-in card", () => {
  it("keeps Continue with Google as the primary action", () => {
    render(<SignInView from="/portal" dino={null} eyebrow={null} />);
    expect(
      screen.getByRole("button", { name: "Continue with Google" }),
    ).toBeTruthy();
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "Become a member.",
    );
  });

  it("shows why a Google sign-in was refused", () => {
    render(
      <SignInView
        from="/portal"
        dino={null}
        eyebrow={null}
        error="That Google account could not be used to sign in. Use an account with a verified email."
      />,
    );
    expect(screen.getByRole("alert").textContent).toContain("verified email");
  });
});
