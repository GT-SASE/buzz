import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, mock } from "bun:test";

const signOuts: number[] = [];
mock.module("~/app/portal/_components/auth-actions", () => ({
  signOutOfPortal: async () => {
    signOuts.push(Date.now());
  },
}));

const { SignOutButton } =
  await import("~/app/portal/_components/sign-out-button");
const { getQueryClient } = await import("~/rpc/browser-query-client");

afterEach(() => {
  cleanup();
  signOuts.length = 0;
  getQueryClient().clear();
});

describe("SignOutButton", () => {
  it("empties the browser query cache and still runs the sign-out action", async () => {
    const queryClient = getQueryClient();
    queryClient.setQueryData(["members", "roster"], [{ email: "a@b.c" }]);
    expect(queryClient.getQueryCache().getAll()).toHaveLength(1);

    render(<SignOutButton />);
    await userEvent.click(screen.getByRole("button", { name: "Sign out" }));

    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
    expect(queryClient.getQueryData(["members", "roster"])).toBeUndefined();
    expect(signOuts).toHaveLength(1);
  });
});
