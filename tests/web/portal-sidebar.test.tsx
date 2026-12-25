import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, mock, vi } from "bun:test";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    prefetch,
    ...props
  }: {
    href: string;
    children: ReactNode;
    prefetch?: boolean;
  }) => (
    <a href={href} data-prefetch={String(prefetch)} {...props}>
      {children}
    </a>
  ),
}));

const { PortalTabs, SidebarContents } =
  await import("~/app/portal/_components/portal-sidebar");
const { adminNav, portalNav } = await import("~/data/portal");

afterEach(cleanup);

function renderAt(
  pathname: string,
  isOfficer: boolean,
  onNavigate?: () => void,
) {
  render(
    <SidebarContents
      isOfficer={isOfficer}
      name="Ada Lovelace"
      email="ada@example.com"
      signOut={<button type="button">Sign out</button>}
      pathname={pathname}
      onNavigate={onNavigate}
    />,
  );
  return within(screen.getByRole("navigation", { name: "Portal" }));
}

const labels = (nav: ReturnType<typeof renderAt>) =>
  nav.getAllByRole("link").map((link) => link.textContent);

describe("portal sidebar", () => {
  it("shows a member the member links and no view switcher", () => {
    const nav = renderAt("/portal", false);
    expect(labels(nav)).toEqual(portalNav.map((link) => link.label));
    expect(screen.queryByRole("group", { name: "View" })).toBeNull();
    expect(screen.getByText("Ada Lovelace")).toBeTruthy();
    expect(screen.getByText("ada@example.com")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeTruthy();
  });

  it("shows the email alone without duplicating it when name is absent", () => {
    render(
      <SidebarContents
        isOfficer={false}
        name={null}
        email="ada@example.com"
        signOut={<button type="button">Sign out</button>}
        pathname="/portal"
      />,
    );
    expect(screen.getAllByText("ada@example.com")).toHaveLength(1);
  });

  it("marks the exact route with aria-current=page", () => {
    const nav = renderAt("/portal", false);
    expect(
      nav.getByRole("link", { name: "My card" }).getAttribute("aria-current"),
    ).toBe("page");
    expect(
      nav.getByRole("link", { name: "Events" }).getAttribute("aria-current"),
    ).toBeNull();
  });

  it("puts an officer on a nested admin route in the officer view", () => {
    const nav = renderAt("/portal/admin/members/abc", true);
    const view = within(screen.getByRole("group", { name: "View" }));
    expect(
      view.getByRole("link", { name: "Officer" }).getAttribute("aria-current"),
    ).toBe("true");
    expect(
      view.getByRole("link", { name: "Member" }).getAttribute("aria-current"),
    ).toBeNull();
    // The handover is a super admin's, so an officer is not offered it.
    expect(labels(nav)).toEqual(
      adminNav
        .filter((link) => !("superAdminOnly" in link))
        .map((link) => link.label),
    );
    expect(labels(nav)).not.toContain("Officer handover");
    expect(
      nav.getByRole("link", { name: "Members" }).getAttribute("aria-current"),
    ).toBe("true");
    expect(
      nav.getByRole("link", { name: "Events" }).getAttribute("aria-current"),
    ).toBeNull();
  });

  it("offers a super admin every officer link", () => {
    render(
      <SidebarContents
        isOfficer
        isSuperAdmin
        name="Ada Lovelace"
        email="ada@example.com"
        signOut={<button type="button">Sign out</button>}
        pathname="/portal/admin/handover"
      />,
    );
    const nav = within(screen.getByRole("navigation", { name: "Portal" }));
    expect(labels(nav)).toEqual(adminNav.map((link) => link.label));
    expect(
      nav
        .getByRole("link", { name: "Officer handover" })
        .getAttribute("aria-current"),
    ).toBe("page");
  });

  it("puts an officer off the admin routes in the member view", () => {
    const nav = renderAt("/portal", true);
    const view = within(screen.getByRole("group", { name: "View" }));
    expect(
      view.getByRole("link", { name: "Member" }).getAttribute("aria-current"),
    ).toBe("true");
    expect(
      view.getByRole("link", { name: "Officer" }).getAttribute("aria-current"),
    ).toBeNull();
    expect(labels(nav)).toEqual(portalNav.map((link) => link.label));
  });

  it("keeps an officer scanning in at the door in the member view", () => {
    const nav = renderAt("/portal/check-in", true);
    const view = within(screen.getByRole("group", { name: "View" }));
    expect(
      view.getByRole("link", { name: "Member" }).getAttribute("aria-current"),
    ).toBe("true");
    expect(
      nav.getByRole("link", { name: "Check in" }).getAttribute("aria-current"),
    ).toBe("page");
  });

  it("does not prefetch the marketing home page from the logo link", () => {
    const nav = renderAt("/portal", false);
    const logo = document.querySelector('a[href="/"]')!;
    expect(logo.getAttribute("data-prefetch")).toBe("false");
    // The nav links keep Next's default prefetch.
    for (const link of nav.getAllByRole("link")) {
      expect(link.getAttribute("data-prefetch")).toBe("undefined");
    }
  });

  it("closes the menu on any link, the page already open included", async () => {
    const onNavigate = vi.fn();
    const nav = renderAt("/portal", true, onNavigate);
    await userEvent.click(nav.getByRole("link", { name: "My card" }));
    await userEvent.click(screen.getByRole("link", { name: "Officer" }));
    expect(onNavigate).toHaveBeenCalledTimes(2);
  });
});

describe("the phone's bottom bar", () => {
  function tabsAt(
    pathname: string,
    officerView = false,
    onMenu: () => void = () => undefined,
  ) {
    render(
      <PortalTabs
        pathname={pathname}
        officerView={officerView}
        onMenu={onMenu}
      />,
    );
    return within(screen.getByRole("navigation", { name: "Portal tabs" }));
  }

  const current = (element: HTMLElement) =>
    element.getAttribute("aria-current");

  it("has Card, Check in, Events and Menu, and marks the page it is on", () => {
    const bar = tabsAt("/portal");
    expect(bar.getAllByRole("link").map((link) => link.textContent)).toEqual([
      "Card",
      "Check in",
      "Events",
    ]);
    expect(current(bar.getByRole("link", { name: "Card" }))).toBe("page");
    expect(current(bar.getByRole("link", { name: "Events" }))).toBeNull();
    expect(current(bar.getByRole("button", { name: "Menu" }))).toBeNull();
  });

  it("marks Menu on a page that only the menu lists", () => {
    const bar = tabsAt("/portal/settings");
    expect(current(bar.getByRole("button", { name: "Menu" }))).toBe("true");
    for (const link of bar.getAllByRole("link")) {
      expect(current(link)).toBeNull();
    }
  });

  it("marks Card on the pages only the card links to", () => {
    for (const pathname of ["/portal/leaderboard", "/portal/committees"]) {
      const bar = tabsAt(pathname);
      expect(current(bar.getByRole("link", { name: "Card" }))).toBe("true");
      expect(current(bar.getByRole("button", { name: "Menu" }))).toBeNull();
      cleanup();
    }
  });

  it("sends Events to the officer's list in the officer view", () => {
    const bar = tabsAt("/portal/admin/events/e1", true);
    const events = bar.getByRole("link", { name: "Events" });
    expect(events.getAttribute("href")).toBe("/portal/admin");
    expect(current(events)).toBe("true");
    cleanup();

    const elsewhere = tabsAt("/portal/admin/members", true);
    expect(current(elsewhere.getByRole("link", { name: "Events" }))).toBeNull();
    expect(current(elsewhere.getByRole("button", { name: "Menu" }))).toBe(
      "true",
    );
  });

  it("opens the menu", async () => {
    const onMenu = vi.fn();
    const bar = tabsAt("/portal", false, onMenu);
    await userEvent.click(bar.getByRole("button", { name: "Menu" }));
    expect(onMenu).toHaveBeenCalledTimes(1);
  });

  it("is left out of the menu sheet's own list", () => {
    render(
      <SidebarContents
        isOfficer={false}
        name="Ada Lovelace"
        email="ada@example.com"
        signOut={<button type="button">Sign out</button>}
        pathname="/portal/mentorship"
        omit={["/portal", "/portal/check-in", "/portal/events"]}
      />,
    );
    const nav = within(screen.getByRole("navigation", { name: "Portal" }));
    expect(labels(nav)).toEqual([
      "SASE KIN",
      "Resume",
      "Elections",
      "Settings",
    ]);
    expect(current(nav.getByRole("link", { name: "SASE KIN" }))).toBe("page");
  });
});
