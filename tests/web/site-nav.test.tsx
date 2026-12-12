import { act, cleanup, render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { MouseEvent, ReactNode } from "react";
import { afterEach, describe, expect, it, mock } from "bun:test";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    onClick,
    ...props
  }: {
    href: string;
    children: ReactNode;
    onClick?: (event: MouseEvent<HTMLAnchorElement>) => void;
  }) => (
    <a
      href={href}
      onClick={(event) => {
        onClick?.(event);
        event.preventDefault();
      }}
      {...props}
    >
      {children}
    </a>
  ),
}));

import { SiteNav } from "~/components/site/site-nav";
import { navGroups } from "~/data/site";

/** Where the page is scrolled to, and the scroll event the browser would fire. */
function scrollTo(y: number) {
  Object.defineProperty(window, "scrollY", { value: y, configurable: true });
  act(() => {
    window.dispatchEvent(new Event("scroll"));
  });
}

afterEach(() => {
  cleanup();
  scrollTo(0);
});

const group = navGroups.find(
  (candidate) => candidate.href !== "/join" && candidate.items.length > 0,
)!;

describe("site nav dropdowns", () => {
  it("closes the open dropdown when one of its links is followed", async () => {
    const user = userEvent.setup();
    const { container } = render(<SiteNav />);
    const menu = container.querySelector("details")!;

    menu.open = true;
    expect(menu.open).toBe(true);

    const item = group.items[0]!;
    const link = [...menu.querySelectorAll("a")].find(
      (anchor) => anchor.textContent === item.label,
    )!;
    await user.click(link);

    expect(menu.open).toBe(false);
  });
});

describe("site nav scroll tint", () => {
  const tinted = (container: HTMLElement) =>
    container.querySelector("header")!.classList.contains("bg-paper/90");

  it("is a tint at the top and opaque paper once the page scrolls", () => {
    const { container } = render(<SiteNav />);
    expect(tinted(container)).toBe(true);

    scrollTo(200);
    expect(tinted(container)).toBe(false);
    expect(
      container.querySelector("header")!.classList.contains("bg-paper"),
    ).toBe(true);

    scrollTo(0);
    expect(tinted(container)).toBe(true);
  });

  it("starts opaque when the page loads already scrolled down", () => {
    Object.defineProperty(window, "scrollY", {
      value: 500,
      configurable: true,
    });
    const { container } = render(<SiteNav />);
    expect(tinted(container)).toBe(false);
  });
});
