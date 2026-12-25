"use client";

import { CalendarDays, IdCard, Menu, QrCode, X } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";

import { Wordmark } from "~/components/site";
import { Button } from "~/components/ui/button";
import { adminNav, portalNav } from "~/data/portal";
import { cn } from "~/lib/utils";

type SidebarProps = {
  isOfficer: boolean;
  /** Adds the officer links only a super admin can use. */
  isSuperAdmin?: boolean;
  name: string | null;
  email: string | null;
  /** The server-action sign-out form, passed in so this file stays client-only. */
  signOut: React.ReactNode;
};

/** The officer view is `/portal/admin` and everything under it. */
function isOfficerPath(pathname: string) {
  return pathname === "/portal/admin" || pathname.startsWith("/portal/admin/");
}

/** The phone's bottom bar. The Menu sheet lists every other link. */
function phoneTabs(officerView: boolean) {
  return [
    { href: "/portal", label: "Card", icon: IdCard },
    { href: "/portal/check-in", label: "Check in", icon: QrCode },
    // Each view has its own events page.
    {
      href: officerView ? "/portal/admin" : "/portal/events",
      label: "Events",
      icon: CalendarDays,
    },
  ] as const;
}

/** Pages the card links to and no menu lists. */
const fromCard = ["/portal/leaderboard", "/portal/committees"];

/** `page` on a tab's own route, `true` on a page under it. */
function tabCurrent(
  href: string,
  pathname: string,
): "page" | "true" | undefined {
  if (pathname === href) return "page";
  // Every portal page is under `/portal`, so Card claims only its own.
  if (href === "/portal") {
    return fromCard.includes(pathname) ? "true" : undefined;
  }
  // Every officer page is under `/portal/admin`: Events claims the events.
  const under = href === "/portal/admin" ? "/portal/admin/events" : href;
  return pathname.startsWith(`${under}/`) ? "true" : undefined;
}

const tabClass = (current: boolean) =>
  cn(
    "flex min-h-11 min-w-0 flex-col items-center justify-center gap-0.5 rounded-xl text-xs font-bold motion-safe:active:translate-y-px",
    current ? "bg-navy-deep text-white" : "text-navy-deep active:bg-dino-pale",
  );

export function PortalTabs({
  pathname,
  officerView,
  onMenu,
}: {
  pathname: string;
  officerView: boolean;
  onMenu: () => void;
}) {
  const tabs = phoneTabs(officerView).map((tab) => ({
    ...tab,
    current: tabCurrent(tab.href, pathname),
  }));
  // A page with no tab of its own was reached through the menu.
  const inMenu = tabs.every((tab) => !tab.current);

  return (
    <nav
      aria-label="Portal tabs"
      // styles/portal.css keeps the page and the toasts clear of `portal-tabs`.
      className="portal-tabs border-navy-deep fixed inset-x-0 bottom-0 z-40 border-t-2 bg-white pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] lg:hidden"
    >
      <ul role="list" className="grid h-16 grid-cols-4 gap-1 p-1">
        {tabs.map(({ href, label, icon: Icon, current }) => (
          <li key={label} className="grid">
            <Link
              href={href}
              aria-current={current}
              className={tabClass(!!current)}
            >
              <Icon aria-hidden="true" className="size-5" />
              {label}
            </Link>
          </li>
        ))}
        <li className="grid">
          <button
            type="button"
            aria-haspopup="dialog"
            aria-current={inMenu ? "true" : undefined}
            onClick={onMenu}
            className={tabClass(inMenu)}
          >
            <Menu aria-hidden="true" className="size-5" />
            Menu
          </button>
        </li>
      </ul>
    </nav>
  );
}

/** Route links, not panel switchers — real anchors keep prefetch and open-in-tab. */
export function PortalSidebar({
  isOfficer,
  isSuperAdmin,
  name,
  email,
  signOut,
}: SidebarProps) {
  const pathname = usePathname();
  const sheetRef = useRef<HTMLDialogElement>(null);
  const officerView = isOfficer && isOfficerPath(pathname);

  // A link click navigates, so the pathname is the one signal that covers it
  // and the back button alike.
  useEffect(() => {
    sheetRef.current?.close();
  }, [pathname]);

  // The sheet is lg:hidden, so one left open while the window widens would
  // keep its scroll lock with nothing on screen to dismiss.
  useEffect(() => {
    const desktop = window.matchMedia("(min-width: 64rem)");
    const close = () => {
      if (desktop.matches) sheetRef.current?.close();
    };
    desktop.addEventListener("change", close);
    return () => desktop.removeEventListener("change", close);
  }, []);

  return (
    <>
      {/* Mobile: a top bar for the brand, a bottom bar for getting around. */}
      <header className="border-navy-deep sticky top-0 z-40 border-b-2 bg-white pt-[env(safe-area-inset-top)] lg:hidden">
        <div className="flex min-w-0 items-center gap-2.5 px-5 py-3 sm:px-6">
          <Brand />
          {officerView && (
            <span className="bg-navy-deep shrink-0 rounded-full px-2.5 py-1 text-xs font-bold text-white">
              Officer
            </span>
          )}
        </div>
      </header>

      <PortalTabs
        pathname={pathname}
        officerView={officerView}
        onMenu={() => sheetRef.current?.showModal()}
      />

      {/* A native modal <dialog>: the browser traps focus, inerts the page and
          closes on Escape. A press on the backdrop lands on the dialog itself,
          which has no padding or border of its own, so that is the only way the
          target can be the dialog. */}
      {/* react-doctor-disable-next-line react-doctor/no-noninteractive-element-interactions -- backdrop tap on a native modal dialog; Escape and the close button are the keyboard paths */}
      <dialog
        ref={sheetRef}
        aria-label="Portal menu"
        onClick={(event) => {
          if (event.target === event.currentTarget) event.currentTarget.close();
        }}
        className="fixed inset-y-0 right-auto left-0 m-0 h-full max-h-none w-72 max-w-[85vw] -translate-x-full overflow-hidden border-0 p-0 opacity-0 shadow-lg transition-[translate,opacity,display,overlay] transition-discrete duration-300 ease-out backdrop:bg-black/0 backdrop:transition-[background-color,display,overlay] backdrop:transition-discrete backdrop:duration-300 open:block open:translate-x-0 open:opacity-100 open:backdrop:bg-black/50 motion-reduce:transition-none motion-reduce:backdrop:transition-none lg:hidden starting:open:-translate-x-full starting:open:opacity-0 starting:open:backdrop:bg-black/0"
      >
        <div className="border-navy-deep flex h-full flex-col overflow-y-auto overscroll-contain border-r-2 bg-white pt-[max(0.75rem,env(safe-area-inset-top))] pb-[max(1rem,env(safe-area-inset-bottom))]">
          <div className="border-navy-deep flex items-center justify-between border-b-2 px-4 pb-3">
            <Brand />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label="Close menu"
              onClick={() => sheetRef.current?.close()}
              className="active:bg-dino-pale size-11"
            >
              <X aria-hidden="true" className="size-6" />
            </Button>
          </div>
          <SidebarContents
            isOfficer={isOfficer}
            isSuperAdmin={isSuperAdmin}
            name={name}
            email={email}
            signOut={signOut}
            pathname={pathname}
            onNavigate={() => sheetRef.current?.close()}
            omit={phoneTabs(officerView).map((tab) => tab.href)}
          />
        </div>
      </dialog>

      {/* Desktop: a fixed-width column that stays put while the page scrolls. */}
      <aside className="border-navy-deep z-40 hidden w-64 shrink-0 border-r-2 bg-white lg:sticky lg:top-0 lg:flex lg:h-dvh lg:flex-col lg:overflow-y-auto">
        <SidebarContents
          isOfficer={isOfficer}
          isSuperAdmin={isSuperAdmin}
          name={name}
          email={email}
          signOut={signOut}
          pathname={pathname}
        />
      </aside>
    </>
  );
}

function Brand() {
  return (
    <Link
      href="/"
      // Every portal page would otherwise prefetch the marketing home page.
      prefetch={false}
      className="inline-flex min-h-11 shrink-0 items-center rounded-md"
    >
      <Wordmark tone="dark" />
    </Link>
  );
}

export function SidebarContents({
  isOfficer,
  isSuperAdmin = false,
  name,
  email,
  signOut,
  pathname,
  onNavigate,
  omit = [],
}: SidebarProps & {
  pathname: string;
  /** Closes the mobile sheet, including on a link to the page already open. */
  onNavigate?: () => void;
  /** Links the phone's bottom bar already has. */
  omit?: readonly string[];
}) {
  // Derived from the URL, so a link is the whole switch: no cookie, no state.
  const officerView = isOfficer && isOfficerPath(pathname);
  const links = (
    officerView
      ? adminNav.filter((link) => isSuperAdmin || !("superAdminOnly" in link))
      : portalNav
  ).filter((link) => !omit.includes(link.href));

  // Longest matching href wins, so a nested route lights one link rather than
  // putting aria-current="page" on itself and on its parent.
  let activeHref = "";
  for (const link of links) {
    const matches =
      pathname === link.href || pathname.startsWith(`${link.href}/`);
    if (matches && link.href.length > activeHref.length) activeHref = link.href;
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-6 px-4 py-4">
      <div className="hidden lg:block">
        <Brand />
      </div>

      {isOfficer && (
        <div
          role="group"
          aria-label="View"
          className="border-navy-deep grid grid-cols-2 gap-1 rounded-full border-2 p-1"
        >
          {[
            { href: "/portal/admin", label: "Officer", selected: officerView },
            { href: "/portal", label: "Member", selected: !officerView },
          ].map((view) => (
            <Link
              key={view.href}
              href={view.href}
              onClick={onNavigate}
              aria-current={view.selected ? "true" : undefined}
              className={cn(
                "text-body-sm flex min-h-11 items-center justify-center rounded-full font-bold transition-colors motion-safe:active:translate-y-px",
                view.selected
                  ? "bg-navy-deep text-white"
                  : "text-navy-deep hover:bg-dino-pale active:bg-dino-pale",
              )}
            >
              {view.label}
            </Link>
          ))}
        </div>
      )}

      <nav aria-label="Portal">
        <ul role="list" className="grid gap-1">
          {links.map((link) => {
            const active = link.href === activeHref;

            return (
              <li key={link.href}>
                {/* "page" only on an exact match: on a detail route the
                    breadcrumb is the current page, and this link is not. */}
                <Link
                  href={link.href}
                  onClick={onNavigate}
                  aria-current={
                    !active
                      ? undefined
                      : pathname === link.href
                        ? "page"
                        : "true"
                  }
                  className={cn(
                    "text-body-sm flex min-h-11 items-center rounded-xl px-3 transition-colors motion-safe:active:translate-y-px",
                    active
                      ? "bg-navy-deep active:bg-navy font-extrabold text-white"
                      : "text-navy-deep hover:bg-dino-pale active:bg-dino-pale font-semibold",
                  )}
                >
                  {link.label}
                </Link>
              </li>
            );
          })}
        </ul>
      </nav>

      <div className="border-navy-deep mt-auto grid gap-1 border-t-2 pt-4">
        <div className="px-3 pb-1">
          <p className="text-navy-deep text-body-sm truncate font-extrabold">
            {name ?? email}
          </p>
          {name && email && (
            <p className="text-ink-muted truncate text-xs">{email}</p>
          )}
        </div>
        {signOut}
      </div>
    </div>
  );
}
