/**
 * The warning the officer editors share
 * (sites/web/src/app/portal/_lib/use-warn-before-leaving.ts).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  setSystemTime,
  vi,
} from "bun:test";
import type { AnchorHTMLAttributes } from "react";

import { useWarnBeforeLeaving } from "../../sites/web/src/app/portal/_lib/use-warn-before-leaving";

const realConfirm = window.confirm;
const confirm = vi.fn(() => false);
// Sees a click the warning let through, as React and <Link> would, and stops the
// test browser from following it.
const followed = vi.fn((event: Event) => event.preventDefault());

beforeEach(() => {
  confirm.mockClear();
  followed.mockClear();
  window.confirm = confirm;
  document.addEventListener("click", followed, true);
});
afterEach(() => {
  cleanup();
  document.removeEventListener("click", followed, true);
  window.confirm = realConfirm;
  setSystemTime();
});

function Form({ dirty }: { dirty: boolean }) {
  useWarnBeforeLeaving(dirty);
  return null;
}

/** Two forms and one link, as site content has a form for each section. */
function open(link: AnchorHTMLAttributes<HTMLAnchorElement>, dirty = true) {
  render(
    <>
      <Form dirty={dirty} />
      <Form dirty={dirty} />
      <a {...link}>
        <span>Go</span>
      </a>
    </>,
  );
  return screen.getByText("Go");
}

const closingWarns = () => {
  const leaving = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(leaving);
  return leaving.defaultPrevented;
};

describe("leaving a form with unsaved text", () => {
  it("asks once for two forms, and a refused click reaches nothing", () => {
    fireEvent.click(open({ href: "/portal/admin/members" }));

    expect(confirm).toHaveBeenCalledTimes(1);
    expect(confirm).toHaveBeenCalledWith("Leave without saving?");
    expect(followed).not.toHaveBeenCalled();
    expect(closingWarns()).toBe(true);
  });

  it("follows the link once agreed, with no second prompt from the browser", () => {
    confirm.mockReturnValueOnce(true);
    fireEvent.click(open({ href: "/portal/admin/members" }));

    expect(confirm).toHaveBeenCalledTimes(1);
    expect(followed).toHaveBeenCalledTimes(1);
    expect(closingWarns()).toBe(false);
    // A link that turned out to be a download leaves the page open.
    setSystemTime(new Date(Date.now() + 5000));
    expect(closingWarns()).toBe(true);
  });

  it.each([
    ["a hash on this page", { href: "#body" }, {}],
    ["this same path", { href: "/?tab=2" }, {}],
    ["a new tab", { href: "/events", target: "_blank" }, {}],
    ["a download", { href: "/events.ics", download: true }, {}],
    ["another site", { href: "https://example.test/events" }, {}],
    ["a control click", { href: "/events" }, { ctrlKey: true }],
    ["a middle click", { href: "/events" }, { button: 1 }],
  ])("does not ask about %s", (_, link, click) => {
    fireEvent.click(open(link), click);

    expect(confirm).not.toHaveBeenCalled();
    expect(followed).toHaveBeenCalledTimes(1);
  });

  it("does not ask once nothing is unsaved", () => {
    fireEvent.click(open({ href: "/events" }, false));

    expect(confirm).not.toHaveBeenCalled();
    expect(closingWarns()).toBe(false);
  });
});
