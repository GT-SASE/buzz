import { act, cleanup, render, screen } from "@testing-library/react";
import { renderToString } from "react-dom/server";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  jest,
  spyOn,
} from "bun:test";

import { RecruitingGate } from "~/components/site/recruiting-gate";

const SECOND = 1000;
const MAX_TIMEOUT = 2 ** 31 - 1;

// Friday 5 pm Atlanta time. The date is the only thing the tests care about.
const closesAt = Date.parse("2026-09-04T21:00:00Z");

const notice = <p>Applications close Friday at 5 pm.</p>;
const fallback = <p>Applications are closed.</p>;

function at(time: number) {
  jest.useFakeTimers({ now: new Date(time) });
}

beforeEach(() => at(closesAt - 60 * SECOND));

afterEach(() => {
  cleanup();
  jest.useRealTimers();
});

describe("recruiting notice", () => {
  it("shows while applications are open", () => {
    render(<RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>);

    expect(screen.queryByText(/Applications close/)).not.toBeNull();
  });

  it("is gone at the close instant", () => {
    at(closesAt);
    render(<RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>);

    expect(screen.queryByText(/Applications close/)).toBeNull();
  });

  it("is gone after the close instant", () => {
    at(closesAt + 45 * 60 * SECOND);
    render(<RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>);

    expect(screen.queryByText(/Applications close/)).toBeNull();
  });

  it("shows the closed copy in its place once closed", () => {
    at(closesAt + SECOND);
    render(
      <RecruitingGate closesAt={closesAt} closed={fallback}>
        {notice}
      </RecruitingGate>,
    );

    expect(screen.queryByText(/Applications close/)).toBeNull();
    expect(screen.queryByText("Applications are closed.")).not.toBeNull();
  });

  it("disappears from a page that is open when applications close", () => {
    render(
      <RecruitingGate closesAt={closesAt} closed={fallback}>
        {notice}
      </RecruitingGate>,
    );
    expect(screen.queryByText(/Applications close/)).not.toBeNull();

    act(() => {
      jest.advanceTimersByTime(59 * SECOND);
    });
    expect(screen.queryByText(/Applications close/)).not.toBeNull();

    act(() => {
      jest.advanceTimersByTime(SECOND);
    });
    expect(screen.queryByText(/Applications close/)).toBeNull();
    expect(screen.queryByText("Applications are closed.")).not.toBeNull();
  });

  it("outlasts the longest timer a browser accepts", () => {
    const far = Date.now() + MAX_TIMEOUT + 5 * SECOND;
    const schedule = spyOn(globalThis, "setTimeout");
    render(<RecruitingGate closesAt={far}>{notice}</RecruitingGate>);

    // A real setTimeout fires at once past 2^31 - 1 ms, which would close the
    // notice early; the fake clock does not, so check the delays asked for.
    const delays = schedule.mock.calls.map(([, delay]) => Number(delay));
    expect(delays.length).toBeGreaterThan(0);
    expect(Math.max(...delays)).toBeLessThanOrEqual(MAX_TIMEOUT);
    act(() => {
      jest.advanceTimersByTime(1);
    });
    expect(screen.queryByText(/Applications close/)).not.toBeNull();

    act(() => {
      jest.advanceTimersByTime(MAX_TIMEOUT);
    });
    expect(screen.queryByText(/Applications close/)).not.toBeNull();

    act(() => {
      jest.advanceTimersByTime(5 * SECOND);
    });
    expect(screen.queryByText(/Applications close/)).toBeNull();
    schedule.mockRestore();
  });

  it("leaves no timer behind when the page goes away", () => {
    const { unmount } = render(
      <RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>,
    );
    expect(jest.getTimerCount()).toBe(1);

    unmount();
    expect(jest.getTimerCount()).toBe(0);
  });

  it("sets no timer for a cycle that has closed", () => {
    at(closesAt + SECOND);
    render(<RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>);

    expect(jest.getTimerCount()).toBe(0);
  });
});

describe("prerendered notice", () => {
  const serverHtml = () =>
    renderToString(
      <RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>,
    );

  function hydrate(html: string) {
    const container = document.createElement("div");
    container.innerHTML = html;
    document.body.append(container);
    return render(
      <RecruitingGate closesAt={closesAt}>{notice}</RecruitingGate>,
      { container, hydrate: true },
    );
  }

  it("is in the static HTML the server sends", () => {
    expect(serverHtml()).toContain("Applications close Friday at 5 pm.");
  });

  it("hydrates without a mismatch while open", () => {
    const html = serverHtml();
    const errors = spyOn(console, "error").mockImplementation(() => undefined);

    hydrate(html);

    expect(screen.queryByText(/Applications close/)).not.toBeNull();
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });

  it("drops a notice that was already stale when the page was served", () => {
    const html = serverHtml();
    at(closesAt + 30 * 60 * SECOND);
    const errors = spyOn(console, "error").mockImplementation(() => undefined);

    hydrate(html);

    expect(screen.queryByText(/Applications close/)).toBeNull();
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });
});
