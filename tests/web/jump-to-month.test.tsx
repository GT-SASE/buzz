import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { renderToString } from "react-dom/server";
import {
  afterAll,
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  setSystemTime,
  spyOn,
} from "bun:test";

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

const { JumpToMonth } = await import("~/components/site/jump-to-month");

const logged = spyOn(console, "error").mockImplementation(() => undefined);

/**
 * Opens a page the server rendered in January, showing `shown`, and returns the
 * text it was served with.
 */
function visit(shown: string) {
  const page = <JumpToMonth shown={shown} serverMonth="2027-01" />;
  const container = document.createElement("div");
  container.innerHTML = renderToString(page);
  document.body.append(container);
  const served = container.textContent;
  render(page, { container, hydrate: true });
  return served;
}

// Noon on February 1 in Atlanta.
beforeEach(() => setSystemTime(new Date("2027-02-01T17:00:00Z")));
afterEach(() => {
  cleanup();
  setSystemTime();
  logged.mockClear();
});
afterAll(() => logged.mockRestore());

const href = (name: string) =>
  screen.getByRole("link", { name }).getAttribute("href");

describe("the jump to the current month", () => {
  it("appears on a page left showing last month", () => {
    expect(visit("2027-01")).toBe("");

    expect(href("Jump to February 2027")).toBe("/events/month/2027-02");
    expect(logged).not.toHaveBeenCalled();
  });

  it("points at the visitor's month, not the server's", () => {
    expect(visit("2027-03")).toBe("Jump to January 2027");

    expect(href("Jump to February 2027")).toBe("/events/month/2027-02");
    expect(logged).not.toHaveBeenCalled();
  });

  it("is absent from the current month's page", () => {
    setSystemTime(new Date("2027-01-10T17:00:00Z"));
    visit("2027-01");

    expect(screen.queryByRole("link")).toBeNull();
    expect(logged).not.toHaveBeenCalled();
  });
});
