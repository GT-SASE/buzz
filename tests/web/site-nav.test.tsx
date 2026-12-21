import { act, cleanup, render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { MouseEvent, ReactNode } from "react";
import { afterEach, describe, expect, it, mock } from "bun:test";

let pathname = "/events";
mock.module("next/navigation", () => ({ usePathname: () => pathname }));

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    onClick,
    prefetch,
    ...props
  }: {
    href: string;
    children: ReactNode;
    onClick?: (event: MouseEvent<HTMLAnchorElement>) => void;
    prefetch?: boolean;
  }) => (
    <a
      href={href}
      data-prefetch={String(prefetch)}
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

const { SiteNav } = await import("~/components/site/site-nav");
const { navGroups } = await import("~/data/site");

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
  pathname = "/events";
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

  it("supports ArrowDown, ArrowUp and Escape keyboard navigation inside dropdowns", async () => {
    const user = userEvent.setup();
    const { container } = render(<SiteNav />);
    const menu = container.querySelector("details")!;
    const summary = menu.querySelector("summary")!;
    const links = [...menu.querySelectorAll("a")];

    expect(summary.getAttribute("aria-current")).toBe("true");
    expect(links[0]?.getAttribute("aria-current")).toBe("page");
    expect(links[1]?.getAttribute("aria-current")).toBeNull();

    summary.focus();
    await user.keyboard("{ArrowDown}");
    expect(menu.open).toBe(true);
    expect(document.activeElement).toBe(links[0]);

    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(links[1]);

    await user.keyboard("{ArrowUp}");
    expect(document.activeElement).toBe(links[0]);

    await user.keyboard("{Escape}");
    expect(menu.open).toBe(false);
    expect(document.activeElement).toBe(summary);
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

describe("site nav home link", () => {
  const homeLink = (container: HTMLElement) =>
    container.querySelector('nav a[href="/"]')!;

  it("does not prefetch the page it is already on", () => {
    pathname = "/";
    const { container } = render(<SiteNav />);
    expect(homeLink(container).getAttribute("data-prefetch")).toBe("false");
  });

  it("keeps Next's default prefetch from every other page", () => {
    const { container } = render(<SiteNav />);
    expect(homeLink(container).getAttribute("data-prefetch")).toBe("undefined");
  });
});
