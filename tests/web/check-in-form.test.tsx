import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { EventService } from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  vi,
} from "bun:test";

import { rpcWrapper } from "../helpers/rpc";
import { push } from "../mocks/next-navigation";

const checkIn = vi.fn(async (request: { code: string }) => {
  void request;
  return {
    eventTitle: "Fall GBM",
    pointsEarned: 15,
    totalPoints: 40,
    totalEvents: 3,
  };
});
const toastError = vi.fn();
const cameraFail = { current: false };
const peek = {
  event: undefined as
    | undefined
    | {
        title: string;
        startsAt: ReturnType<typeof timestampFromDate>;
        location?: string;
        pointsValue: number;
        checkInOpen: boolean;
      },
};

const toastSuccess = vi.fn();
mock.module("sonner", () => ({
  toast: {
    success: (...args: unknown[]) => toastSuccess(...args),
    error: (...args: unknown[]) => toastError(...args),
  },
}));

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));

const { useEffect } = await import("react");
const actualScanner =
  (await import("~/app/portal/(member)/check-in/scanner")) as Record<
    string,
    unknown
  >;
mock.module("~/app/portal/(member)/check-in/scanner", () => {
  return {
    ...actualScanner,
    Scanner: ({
      onDetect,
      onUnavailable,
    }: {
      onDetect: (code: string) => void;
      onUnavailable: (reason: string) => void;
    }) => {
      useEffect(() => {
        if (cameraFail.current) onUnavailable("This device has no camera.");
      }, [onUnavailable]);
      return cameraFail.current ? null : (
        <button data-testid="scanner" onClick={() => onDetect("WXYZ6789")} />
      );
    },
  };
});

const { CheckInForm } =
  await import("~/app/portal/(member)/check-in/check-in-form");
const { checkInPath, signInPath } = await import("~/app/portal/_lib/paths");

let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];
const mount = (initialCode: string) =>
  render(<CheckInForm initialCode={initialCode} />, { wrapper });

describe("CheckInForm", () => {
  afterEach(() => {
    cleanup();
  });

  beforeEach(() => {
    push.mockReset();
    peek.event = undefined;
    checkIn.mockClear();
    toastError.mockReset();
    cameraFail.current = false;
    ({ wrapper } = rpcWrapper(({ service }) => {
      service(EventService, {
        peek: () => ({ event: peek.event }),
        checkIn: (request) => checkIn(request),
      });
    }));
  });

  it("when the camera cannot start, tells the member to scan with their phone or ask an officer", async () => {
    cameraFail.current = true;
    mount("");

    expect(await screen.findByText("Camera is off")).toBeTruthy();
    expect(screen.getByText("This device has no camera.")).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(checkIn).not.toHaveBeenCalled();
  });

  it("shows the scanner when the camera is available, with no typed-code field", () => {
    mount("");

    expect(screen.getByTestId("scanner")).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("asks for a tap before checking in a code that arrived in the URL", async () => {
    const user = userEvent.setup();
    mount("ABCD2345");

    expect(screen.getByText("Check in to this event?")).toBeTruthy();
    expect(checkIn).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "Check in" }));
    await waitFor(() => expect(checkIn).toHaveBeenCalledTimes(1));
    expect(checkIn.mock.calls[0]?.[0]).toMatchObject({ code: "ABCD2345" });
  });

  it("shows the points and the totals once the check-in goes through", async () => {
    const user = userEvent.setup();
    mount("ABCD2345");

    await user.click(screen.getByRole("button", { name: "Check in" }));
    expect(await screen.findByText("+15")).toBeTruthy();
    expect(screen.getByText("Fall GBM")).toBeTruthy();
    expect(document.body.textContent).toContain("40 points across 3 events.");
    // The screen says it; a toast would say it twice.
    expect(toastSuccess).not.toHaveBeenCalled();
  });

  it("names the event on the confirm screen, and says when it is closed", async () => {
    peek.event = {
      title: "Fall GBM",
      startsAt: timestampFromDate(new Date("2026-10-14T18:00:00Z")),
      location: "Klaus 1443",
      pointsValue: 15,
      checkInOpen: true,
    };
    const { unmount } = mount("ABCD2345");
    expect(await screen.findByText("Check in to Fall GBM?")).toBeTruthy();
    expect(screen.getByText("+15 pts")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Check in" })).toBeTruthy();
    unmount();

    peek.event = { ...peek.event, checkInOpen: false };
    mount("ABCD2345");
    expect(
      await screen.findByText("Check-in for this event is closed."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Check in" })).toBeNull();
  });

  it("says check-in has yet to open, not that it closed, for a code scanned early", async () => {
    peek.event = {
      title: "Fall GBM",
      startsAt: timestampFromDate(new Date(Date.now() + 3 * 60 * 60 * 1000)),
      pointsValue: 15,
      checkInOpen: false,
    };
    mount("ABCD2345");
    expect(
      await screen.findByText("Check-in opens two hours before the start."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Check in" })).toBeNull();
  });

  it("tells a member who is already in so, without calling it a failure", async () => {
    const user = userEvent.setup();
    checkIn.mockImplementationOnce(() =>
      Promise.reject(
        new ConnectError(
          "You are already checked in to this event.",
          Code.AlreadyExists,
        ),
      ),
    );
    mount("ABCD2345");

    await user.click(screen.getByRole("button", { name: "Check in" }));

    expect(await screen.findByText("Already checked in")).toBeTruthy();
    expect(screen.getByRole("link", { name: "See your card" })).toBeTruthy();
    expect(screen.queryByText("Not checked in")).toBeNull();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("sends the same code again after the connection dropped", async () => {
    const user = userEvent.setup();
    checkIn.mockImplementationOnce(() =>
      Promise.reject(new ConnectError("Load failed", Code.Unknown)),
    );
    mount("ABCD2345");

    await user.click(screen.getByRole("button", { name: "Check in" }));
    await user.click(await screen.findByRole("button", { name: "Try again" }));

    expect(await screen.findByText("+15")).toBeTruthy();
    expect(checkIn.mock.calls.map(([request]) => request.code)).toEqual([
      "ABCD2345",
      "ABCD2345",
    ]);
  });

  it("reads a scanned #code= and clears it from the address bar once used", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/portal/check-in#code=ABCD2345");
    mount("");

    expect(screen.getByText("Check in to this event?")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Check in" }));
    await waitFor(() => expect(checkIn).toHaveBeenCalledTimes(1));
    expect(checkIn.mock.calls[0]?.[0]).toMatchObject({ code: "ABCD2345" });
    expect(window.location.hash).toBe("");
  });

  it("sends an expired session back to sign-in", async () => {
    const user = userEvent.setup();
    checkIn.mockImplementationOnce(() =>
      Promise.reject(new ConnectError("UNAUTHORIZED", Code.Unauthenticated)),
    );
    mount("ABCD2345");

    await user.click(screen.getByRole("button", { name: "Check in" }));

    await waitFor(() =>
      expect(push).toHaveBeenCalledWith(signInPath(checkInPath("ABCD2345"))),
    );
    expect(toastError).not.toHaveBeenCalled();
  });

  it("says why a code was refused, in the server's words and without Connect's code prefix", async () => {
    const user = userEvent.setup();
    checkIn.mockImplementationOnce(() =>
      Promise.reject(
        new ConnectError("Check-in is closed.", Code.FailedPrecondition),
      ),
    );
    mount("ABCD2345");

    await user.click(screen.getByRole("button", { name: "Check in" }));

    expect(await screen.findByText("Check-in is closed.")).toBeTruthy();
    expect(
      screen.getByText("Not checked in", {
        selector: "[data-slot=alert-title]",
      }),
    ).toBeTruthy();
    expect(toastError).toHaveBeenCalledWith("Not checked in", {
      description: "Check-in is closed.",
    });
    expect(push).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  });

  describe("keyboard and screen-reader focus", () => {
    /** Holds the check-in in flight until `release()`. */
    function holdCheckIn() {
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      checkIn.mockImplementationOnce(async (request) => {
        await gate;
        return {
          eventTitle: "Fall GBM",
          pointsEarned: 15,
          totalPoints: 40,
          totalEvents: 3,
          ...request,
        };
      });
      return release;
    }

    it("does not take focus when the page loads", () => {
      mount("ABCD2345");
      expect(document.activeElement).toBe(document.body);
    });

    it("follows the member from the Check in button to the working card to the result", async () => {
      const release = holdCheckIn();
      const user = userEvent.setup();
      mount("ABCD2345");

      const button = screen.getByRole("button", { name: "Check in" });
      button.focus();
      await user.keyboard("{Enter}");
      const working = await screen.findByText("Checking you in...");
      expect(document.activeElement).toBe(working.parentElement);

      release();
      const result = await screen.findByText("+15");
      expect(document.activeElement?.contains(result)).toBe(true);
      expect(document.activeElement?.getAttribute("role")).toBe("status");
    });

    it("lands on Scan again when the code is refused", async () => {
      checkIn.mockImplementationOnce(() =>
        Promise.reject(
          new ConnectError("Check-in is closed.", Code.FailedPrecondition),
        ),
      );
      const user = userEvent.setup();
      mount("ABCD2345");

      screen.getByRole("button", { name: "Check in" }).focus();
      await user.keyboard("{Enter}");

      const again = await screen.findByRole("button", { name: "Scan again" });
      expect(document.activeElement).toBe(again);
    });

    it("leaves focus alone when the member moved it elsewhere meanwhile", async () => {
      const release = holdCheckIn();
      const user = userEvent.setup();
      mount("ABCD2345");
      const elsewhere = document.createElement("input");
      document.body.append(elsewhere);

      await user.click(screen.getByRole("button", { name: "Check in" }));
      await screen.findByText("Checking you in...");
      elsewhere.focus();
      release();

      await screen.findByText("+15");
      expect(document.activeElement).toBe(elsewhere);
      elsewhere.remove();
    });
  });
});
