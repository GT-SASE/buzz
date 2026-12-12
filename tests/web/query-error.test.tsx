import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, mock, vi } from "bun:test";
import type { ComponentProps, ReactNode } from "react";

import { MentorshipService } from "../../packages/contract/src/gen/buzz/v1/mentorship_pb";
import { NotificationService } from "../../packages/contract/src/gen/buzz/v1/notification_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));
mock.module("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/events",
  useSearchParams: () => new URLSearchParams("event=e1"),
}));

import { QueryError } from "../../sites/web/src/app/portal/_components/query-error";
import { KinGroups } from "../../sites/web/src/app/portal/(member)/mentorship/kin-groups";
import { NotificationSettings } from "../../sites/web/src/app/portal/(member)/settings/notification-settings";

afterEach(cleanup);

const failed = new ConnectError("Something went wrong.", Code.Internal);
const expired = new ConnectError("UNAUTHORIZED", Code.Unauthenticated);

/** Lets the microtask that moves focus after a commit run. */
const settle = () => act(() => Promise.resolve());

/**
 * A portal page in miniature: the layout's main landmark around either the
 * failure or, once the query is pending with nothing cached, a skeleton.
 */
function Screen({
  failedQuery,
  variant,
  extra,
}: {
  failedQuery: ComponentProps<typeof QueryError>["query"] | null;
  variant?: "text" | "card";
  extra?: ReactNode;
}) {
  return (
    <main id="content" tabIndex={-1}>
      {extra}
      {failedQuery === null ? (
        <p>Loading</p>
      ) : (
        <QueryError query={failedQuery} variant={variant} />
      )}
    </main>
  );
}

describe("QueryError", () => {
  it("announces the failure as an alert", () => {
    render(
      <QueryError
        query={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    expect(screen.getByRole("alert").textContent).toBe("Something went wrong.");
  });

  it("announces a card with its title too", () => {
    render(
      <QueryError
        variant="card"
        title="Could not load members."
        query={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("Could not load members.");
    expect(alert.textContent).toContain("Something went wrong.");
    // Outside the alert, so its label turning to "Retrying..." is not read out
    // again as part of it.
    const retry = screen.getByRole("button", { name: "Retry" });
    expect(alert.contains(retry)).toBe(false);
  });

  it("asks the query again when Retry is pressed", async () => {
    const refetch = vi.fn();
    render(
      <QueryError query={{ error: failed, isFetching: false, refetch }} />,
    );

    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Retry" }));

    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("holds Retry while the query is fetching, and it keeps focus", async () => {
    const refetch = vi.fn();
    render(<QueryError query={{ error: failed, isFetching: true, refetch }} />);

    const button = screen.getByRole("button", { name: "Retrying..." });
    expect(button.getAttribute("aria-disabled")).toBe("true");
    button.focus();
    await userEvent.setup().click(button);

    expect(refetch).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(button);
  });

  it("offers no Retry for what asking again cannot change", () => {
    for (const code of [
      Code.NotFound,
      Code.PermissionDenied,
      Code.InvalidArgument,
    ]) {
      const { unmount } = render(
        <QueryError
          query={{
            error: new ConnectError("Nothing here.", code),
            isFetching: false,
            refetch: vi.fn(),
          }}
        />,
      );
      expect(screen.getByRole("alert").textContent).toBe("Nothing here.");
      expect(screen.queryByRole("button")).toBeNull();
      expect(screen.queryByRole("link")).toBeNull();
      unmount();
    }
  });

  it("leaves focus on Retry when the page has no main landmark", async () => {
    const { rerender } = render(
      <QueryError
        query={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    const button = screen.getByRole("button", { name: "Retry" });
    button.focus();
    await userEvent.setup().click(button);
    expect(document.activeElement).toBe(button);

    rerender(<p>Loading</p>);
    await settle();
    expect(document.activeElement).toBe(document.body);
  });

  it("keeps focus on Retry, reading Retrying..., when cached data keeps it on screen", async () => {
    const refetch = vi.fn();
    const { rerender } = render(
      <Screen failedQuery={{ error: failed, isFetching: false, refetch }} />,
    );
    const retry = screen.getByRole("button", { name: "Retry" });
    retry.focus();
    await userEvent.setup().click(retry);
    expect(refetch).toHaveBeenCalledTimes(1);

    // Cached data: the query is fetching, and this stays mounted.
    rerender(
      <Screen failedQuery={{ error: failed, isFetching: true, refetch }} />,
    );
    await settle();

    expect(screen.getByRole("button", { name: "Retrying..." })).toBe(retry);
    expect(document.activeElement).toBe(retry);
  });

  it("moves focus to the page only once Retry has left, not when it is pressed", async () => {
    const refetch = vi.fn();
    const { rerender } = render(
      <Screen failedQuery={{ error: failed, isFetching: false, refetch }} />,
    );
    const retry = screen.getByRole("button", { name: "Retry" });
    retry.focus();
    await userEvent.setup().click(retry);
    await settle();
    expect(document.activeElement).toBe(retry);

    // No cached data: the query went back to pending and the screen swapped
    // this for its skeleton.
    rerender(<Screen failedQuery={null} />);
    await settle();

    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("main"));
  });

  it("rescues focus when a refetch the member did not ask for replaces the error", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("button", { name: "Retry" }).focus();

    // Reconnect or window focus: the query is pending again, no click.
    rerender(<Screen failedQuery={null} />);
    await settle();

    expect(document.activeElement).toBe(screen.getByRole("main"));
  });

  it("rescues focus from the card variant and from the sign-in link", async () => {
    const { rerender } = render(
      <Screen
        variant="card"
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("button", { name: "Retry" }).focus();
    rerender(<Screen variant="card" failedQuery={null} />);
    await settle();
    expect(document.activeElement).toBe(screen.getByRole("main"));

    rerender(
      <Screen
        failedQuery={{ error: expired, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("link", { name: "Sign in" }).focus();
    rerender(<Screen failedQuery={null} />);
    await settle();
    expect(document.activeElement).toBe(screen.getByRole("main"));
  });

  it("moves focus from Retry to Sign in when cached data stays and the error becomes an auth error", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("button", { name: "Retry" }).focus();

    rerender(
      <Screen
        failedQuery={{ error: expired, isFetching: false, refetch: vi.fn() }}
      />,
    );
    await settle();

    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
    expect(document.activeElement).toBe(
      screen.getByRole("link", { name: "Sign in" }),
    );
  });

  it("moves focus from Sign in to Retry when the auth error becomes a retryable one", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: expired, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("link", { name: "Sign in" }).focus();

    rerender(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    await settle();

    expect(screen.queryByRole("link", { name: "Sign in" })).toBeNull();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Retry" }),
    );
  });

  it("keeps focus on the error itself when the new error has no action", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("button", { name: "Retry" }).focus();

    rerender(
      <Screen
        failedQuery={{
          error: new ConnectError("Nothing here.", Code.NotFound),
          isFetching: false,
          refetch: vi.fn(),
        }}
      />,
    );
    await settle();

    const alert = screen.getByRole("alert");
    expect(alert.textContent).toBe("Nothing here.");
    expect(document.activeElement).toBe(alert.parentElement);
    expect(document.activeElement).not.toBe(screen.getByRole("main"));
  });

  it("does not take focus from elsewhere when the action changes", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
        extra={<input aria-label="Search" />}
      />,
    );
    const search = screen.getByRole("textbox", { name: "Search" });
    search.focus();

    rerender(
      <Screen
        failedQuery={{ error: expired, isFetching: false, refetch: vi.fn() }}
        extra={<input aria-label="Search" />}
      />,
    );
    await settle();

    expect(screen.getByRole("link", { name: "Sign in" })).toBeTruthy();
    expect(document.activeElement).toBe(search);
  });

  it("moves focus once, to the page, when the root and its action leave together", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    const main = screen.getByRole("main");
    screen.getByRole("button", { name: "Retry" }).focus();
    const focusMain = vi.spyOn(main, "focus");
    const landed: EventTarget[] = [];
    const record = (event: Event) => landed.push(event.target as EventTarget);
    document.addEventListener("focusin", record);

    rerender(<Screen failedQuery={null} />);
    await settle();
    document.removeEventListener("focusin", record);

    expect(focusMain).toHaveBeenCalledTimes(1);
    expect(landed).toEqual([main]);
    expect(document.activeElement).toBe(main);
  });

  it("does not take focus from elsewhere when it leaves", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
        extra={<input aria-label="Search" />}
      />,
    );
    const search = screen.getByRole("textbox", { name: "Search" });
    search.focus();

    rerender(
      <Screen failedQuery={null} extra={<input aria-label="Search" />} />,
    );
    await settle();

    expect(document.activeElement).toBe(search);
  });

  it("does not override focus the replacement takes for itself", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    screen.getByRole("button", { name: "Retry" }).focus();

    rerender(
      <Screen
        failedQuery={null}
        extra={<input aria-label="Name" autoFocus />}
      />,
    );
    await settle();

    expect(document.activeElement).toBe(
      screen.getByRole("textbox", { name: "Name" }),
    );
  });

  it("leaves focus on <body> when it was not inside and nothing else had it", async () => {
    const { rerender } = render(
      <Screen
        failedQuery={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    expect(document.activeElement).toBe(document.body);

    rerender(<Screen failedQuery={null} />);
    await settle();

    expect(document.activeElement).toBe(document.body);
  });

  it("links an expired session to sign-in, back to this page, with no Retry", () => {
    render(
      <QueryError
        query={{ error: expired, isFetching: false, refetch: vi.fn() }}
      />,
    );

    expect(screen.getByRole("alert").textContent).toBe(
      "Your sign-in expired. Sign in again.",
    );
    const link = screen.getByRole("link", { name: "Sign in" });
    expect(link.getAttribute("href")).toBe(
      "/portal/signin?from=%2Fportal%2Fevents%3Fevent%3De1",
    );
    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
  });
});

describe("a portal screen whose query failed", () => {
  it("shows the settings once Retry gets an answer", async () => {
    const user = userEvent.setup();
    let calls = 0;
    renderWithRpc(<NotificationSettings />, (router) => {
      router.service(NotificationService, {
        mine: () => {
          calls += 1;
          if (calls === 1) throw failed;
          return { eventEmails: true, electionEmails: false };
        },
      });
    });

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Something went wrong.",
    );
    await user.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("Event changes")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(calls).toBe(2);
  });

  it("keeps focus in the page while the retry runs, though Retry is gone", async () => {
    const user = userEvent.setup();
    const gate = Promise.withResolvers<void>();
    let calls = 0;
    renderWithRpc(
      <main id="content" tabIndex={-1}>
        <NotificationSettings />
      </main>,
      (router) => {
        router.service(NotificationService, {
          mine: async () => {
            calls += 1;
            if (calls > 1) await gate.promise;
            if (calls === 2)
              return { eventEmails: true, electionEmails: false };
            throw failed;
          },
        });
      },
    );
    const main = screen.getByRole("main");

    const retry = await screen.findByRole("button", { name: "Retry" });
    retry.focus();
    await user.click(retry);

    // No data was cached, so the query went back to pending: the button the
    // member pressed is gone, and focus must not have gone with it to <body>.
    await waitFor(() => expect(calls).toBe(2));
    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
    expect(document.activeElement).toBe(main);

    gate.resolve();
    expect(await screen.findByText("Event changes")).toBeTruthy();
    expect(document.activeElement).toBe(main);
  });

  it("announces the failure again when Retry fails too", async () => {
    const user = userEvent.setup();
    let calls = 0;
    renderWithRpc(<NotificationSettings />, (router) => {
      router.service(NotificationService, {
        mine: () => {
          calls += 1;
          throw failed;
        },
      });
    });

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    await waitFor(() => expect(calls).toBe(2));
    expect((await screen.findByRole("alert")).textContent).toBe(
      "Something went wrong.",
    );
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("sends an expired session to sign-in instead of offering Retry", async () => {
    renderWithRpc(<NotificationSettings />, (router) => {
      router.service(NotificationService, {
        mine: () => {
          throw expired;
        },
      });
    });

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Your sign-in expired. Sign in again.",
    );
    expect(
      screen.getByRole("link", { name: "Sign in" }).getAttribute("href"),
    ).toBe("/portal/signin?from=%2Fportal%2Fevents%3Fevent%3De1");
    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
  });

  it("retries whichever of two queries failed", async () => {
    const user = userEvent.setup();
    let groupCalls = 0;
    renderWithRpc(<KinGroups signedUp term="Fall 2026" />, (router) => {
      router.service(MentorshipService, {
        groups: () => {
          groupCalls += 1;
          if (groupCalls === 1) throw failed;
          return {
            groups: [
              {
                id: "g1",
                name: "Honeycomb",
                capacity: 6,
                isOpen: true,
                memberCount: 2,
              },
            ],
          };
        },
        myGroup: () => ({}),
      });
    });

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("Honeycomb")).toBeTruthy();
    expect(groupCalls).toBe(2);
  });
});
