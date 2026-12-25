import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { StrictMode } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "bun:test";

import type { UptimeHistory } from "~/lib/uptime";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

// Read when the module loads, so it is set before the import below.
stubEnv("NEXT_PUBLIC_UPTIME_URL", "https://uptime.test/history.json");
const { UptimeBoard: Board } = await import("~/components/site/uptime-board");

// The page renders the two section headings and passes them in.
function UptimeBoard() {
  return (
    <Board
      responseHeading={<h3>Response time, last 24 hours</h3>}
      dailyHeading={<h3>Daily uptime, last 90 days</h3>}
    />
  );
}

const realFetch = globalThis.fetch;

/** A history whose last check just ran, so the board reads "up". */
function history(): UptimeHistory {
  const at = new Date().toISOString();
  return {
    version: 2,
    site: "https://buzz.test",
    checkedAt: at,
    checks: [{ id: "site", name: "Public website", path: "/about" }],
    latest: { site: { up: true, ms: 80 } },
    recent: [{ at, ms: { site: 80 } }],
    days: [
      {
        date: at.slice(0, 10),
        checks: 10,
        up: 10,
        byCheck: { site: { checks: 10, up: 10, totalMs: 800 } },
      },
    ],
    incidents: [],
  };
}

/** Requests the board made, with the signal each carried. */
let requests: { url: string; signal: AbortSignal | null | undefined }[] = [];

function answerWith(
  respond: (signal?: AbortSignal | null) => Promise<Response>,
) {
  globalThis.fetch = ((url: string, init?: RequestInit) => {
    requests.push({ url, signal: init?.signal });
    return respond(init?.signal);
  }) as unknown as typeof fetch;
}

/** Never answers; rejects the way a browser does once the request is aborted. */
const hangUntilAborted = (signal?: AbortSignal | null) =>
  new Promise<Response>((_resolve, reject) => {
    signal?.addEventListener("abort", () =>
      reject(new DOMException("aborted", "AbortError")),
    );
  });

beforeAll(() => {
  requests = [];
});
afterEach(() => {
  cleanup();
  globalThis.fetch = realFetch;
  requests = [];
});
afterAll(unstubAllEnvs);

describe("the uptime board", () => {
  it("shows the latest check once the history arrives", async () => {
    answerWith(() => Promise.resolve(Response.json(history())));
    render(<UptimeBoard />);

    expect(screen.getByText("Loading the latest check…")).toBeTruthy();
    expect(await screen.findByText("Everything is up.")).toBeTruthy();
    expect(requests).toHaveLength(1);
    expect(requests[0]?.url).toBe("https://uptime.test/history.json");
  });

  it("steps through the days with the buttons on the day card", async () => {
    answerWith(() => Promise.resolve(Response.json(history())));
    render(<UptimeBoard />);
    await screen.findByText("Everything is up.");
    const previous = screen.getByRole("button", { name: "Previous day" });
    const next = screen.getByRole("button", { name: "Next day" });
    const day = () => screen.getByRole("heading", { level: 4, name: /,/ });
    const latest = day().textContent;
    expect(next.getAttribute("aria-disabled")).toBe("true");

    fireEvent.click(previous);

    expect(day().textContent).not.toBe(latest);
    expect(screen.getByText("No checks ran this day.")).toBeTruthy();

    fireEvent.click(next);

    expect(day().textContent).toBe(latest);
  });

  it("says the history is unavailable when the file cannot be read", async () => {
    answerWith(() => Promise.resolve(new Response("nope", { status: 500 })));
    render(<UptimeBoard />);

    expect(
      await screen.findByText("Uptime history is not available right now."),
    ).toBeTruthy();
  });

  it("cancels the request when the page is left", () => {
    answerWith(hangUntilAborted);
    const { unmount } = render(<UptimeBoard />);
    const signal = requests[0]?.signal;
    expect(signal?.aborted).toBe(false);

    unmount();

    expect(signal?.aborted).toBe(true);
  });

  it("does not report an outage for a request it cancelled itself", async () => {
    // StrictMode mounts, tears down and mounts again: the first request is
    // aborted, the second is the real one.
    let call = 0;
    answerWith((signal) =>
      ++call === 1
        ? hangUntilAborted(signal)
        : new Promise((resolve) =>
            setTimeout(() => resolve(Response.json(history())), 40),
          ),
    );
    render(
      <StrictMode>
        <UptimeBoard />
      </StrictMode>,
    );

    // Long enough for the aborted request to have rejected.
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(
      screen.queryByText("Uptime history is not available right now."),
    ).toBeNull();
    expect(screen.getByText("Loading the latest check…")).toBeTruthy();

    expect(await screen.findByText("Everything is up.")).toBeTruthy();
    expect(requests).toHaveLength(2);
  });
});
