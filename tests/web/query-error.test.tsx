import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, mock, vi } from "bun:test";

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
    render(
      <QueryError
        query={{ error: failed, isFetching: false, refetch: vi.fn() }}
      />,
    );
    const button = screen.getByRole("button", { name: "Retry" });
    button.focus();
    await userEvent.setup().click(button);
    expect(document.activeElement).toBe(button);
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
