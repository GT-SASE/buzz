"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useId, useRef, useSyncExternalStore } from "react";

import { navGroups, site } from "~/data/site";

/**
 * The interactive half of the public nav. Everything here needs the browser:
 * the scroll tint, the active link, the dropdowns and the mobile sheet.
 *
 * It imports no `cn`, `Button` or icon library on purpose. This file ships in
 * every public page's JS, and `cn` alone drags in tailwind-merge (~28 kB
 * decoded) for class lists that never conflict. The brand and the two Join
 * buttons are static, so `SiteNav` renders them on the server and hands them
 * in as slots.
 */

/** Nav rows, minus Join — the CTA is that link. */
const groups = navGroups.filter((group) => group.href !== "/join");

/** "/events#past" -> "/events" so aria-current only marks the real route. */
const toPath = (href: string) => href.split("#")[0];

const linkBase =
  "text-body-sm relative flex items-center gap-1.5 rounded-md px-2.5 py-2.5 font-semibold whitespace-nowrap transition-colors xl:px-3";

/** Icon button for opening and closing the mobile sheet; inherits the global two-tone focus ring. */
const iconButton =
  "text-navy hover:bg-cream hover:text-navy-deep active:bg-sand/70 inline-flex size-11 shrink-0 items-center justify-center rounded-md transition-colors";

/** Same 24px stroke icons the nav used from lucide, without the library. */
function Icon({
  className,
  children,
}: {
  className: string;
  children: React.ReactNode;
}) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      {children}
    </svg>
  );
}

/** Scrolled past the top, so copy can run under the bar. */
const SCROLLED_AT = 8;

function subscribeToScroll(notify: () => void) {
  window.addEventListener("scroll", notify, { passive: true });
  return () => window.removeEventListener("scroll", notify);
}

const isScrolled = () => window.scrollY > SCROLLED_AT;

/** The server has no scroll position; the bar renders untinted until hydration. */
const isScrolledOnServer = () => false;

/** Closes every open dropdown under `root`, except the one holding `keep`. */
function closeMenus(root: HTMLElement | null, keep?: EventTarget | null) {
  const open =
    root?.querySelectorAll<HTMLDetailsElement>("details[open]") ?? [];
  for (const menu of open) {
    if (!(keep instanceof Node && menu.contains(keep))) menu.open = false;
  }
}

export function SiteNavShell({
  brand,
  cta,
  mobileCta,
}: {
  /** The wordmark, rendered on the server. */
  brand: React.ReactNode;
  /** The Join button for the desktop bar. */
  cta: React.ReactNode;
  /** The Join button at the top of the mobile sheet. */
  mobileCta: React.ReactNode;
}) {
  const scrolled = useSyncExternalStore(
    subscribeToScroll,
    isScrolled,
    isScrolledOnServer,
  );
  const pathname = usePathname();
  const menusRef = useRef<HTMLUListElement>(null);
  const sheetRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const descriptionId = useId();

  // The dropdowns are native <details>, so they open without any script. This
  // only adds what <details> lacks: closing on a press or focus outside, and
  // on Escape.
  useEffect(() => {
    const onOutside = (event: Event) =>
      closeMenus(menusRef.current, event.target);
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      const open =
        menusRef.current?.querySelector<HTMLDetailsElement>("details[open]");
      if (!open) return;
      open.open = false;
      open.querySelector("summary")?.focus();
    };
    document.addEventListener("pointerdown", onOutside);
    document.addEventListener("focusin", onOutside);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onOutside);
      document.removeEventListener("focusin", onOutside);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, []);

  // Back/forward or a same-page tap must never leave the sheet or a dropdown
  // stuck open.
  useEffect(() => {
    sheetRef.current?.close();
    closeMenus(menusRef.current);
  }, [pathname]);

  // The sheet is for narrow viewports; widening past xl closes it so the scroll
  // lock is never left behind after rotating a tablet or resizing a window.
  useEffect(() => {
    const desktop = window.matchMedia("(min-width: 80rem)");
    const close = () => {
      if (desktop.matches) sheetRef.current?.close();
    };
    desktop.addEventListener("change", close);
    return () => desktop.removeEventListener("change", close);
  }, []);

  return (
    <header
      // Scrolling closes the ground: once copy runs under the bar it has to be
      // opaque paper rather than a tint over the text.
      className={`border-gold sticky top-0 z-50 border-b-2 backdrop-blur-md transition-[background-color,box-shadow] duration-300 ${
        scrolled
          ? "bg-paper shadow-[0_1px_12px_rgb(15_31_48/0.07)]"
          : "bg-paper/90"
      }`}
    >
      <nav
        aria-label="Primary"
        className="max-w-content mx-auto flex items-center justify-between gap-3 px-5 py-3 sm:gap-6 sm:px-6 sm:py-4"
      >
        <Link
          href="/"
          // On the home page this link points at itself; prefetching it
          // refetches the page the visitor is already on.
          prefetch={pathname === "/" ? false : undefined}
          className="inline-flex min-h-11 shrink-0 items-center rounded-md"
        >
          {brand}
        </Link>

        <ul ref={menusRef} className="hidden items-center gap-0.5 xl:flex">
          {groups.map((group) => {
            const active =
              pathname === group.href ||
              group.items.some((item) => toPath(item.href) === pathname);
            const linkClass = `${linkBase} ${
              active
                ? "text-navy hover:bg-cream/60 active:bg-sand/60 after:bg-navy after:absolute after:inset-x-2.5 after:bottom-0.5 after:h-0.5 after:rounded-full"
                : "text-ink-muted hover:text-navy hover:bg-cream/60 active:bg-sand/60"
            }`;

            if (group.items.length === 0) {
              return (
                <li key={group.href}>
                  <Link
                    href={group.href}
                    aria-current={active ? "page" : undefined}
                    className={linkClass}
                  >
                    {group.label}
                  </Link>
                </li>
              );
            }

            return (
              <li key={group.href}>
                <details className="group relative">
                  <summary
                    className={`${linkClass} cursor-pointer list-none [&::-webkit-details-marker]:hidden`}
                    aria-current={active ? "true" : undefined}
                    onKeyDown={(event) => {
                      if (event.key !== "ArrowDown") return;
                      event.preventDefault();
                      const details = event.currentTarget.closest("details");
                      if (!details) return;
                      details.open = true;
                      details.querySelector<HTMLAnchorElement>("a")?.focus();
                    }}
                  >
                    {group.label}
                    <Icon className="size-3.5 transition-transform duration-200 group-open:rotate-180">
                      <path d="m6 9 6 6 6-6" />
                    </Icon>
                  </summary>
                  {/* react-doctor-disable-next-line react-doctor/no-transition-all -- no transition-all here; only the native details animate-in utilities */}
                  <div
                    onKeyDown={(event) => {
                      const links = [
                        ...event.currentTarget.querySelectorAll<HTMLAnchorElement>(
                          "a",
                        ),
                      ];
                      if (links.length === 0) return;
                      const current = links.indexOf(
                        document.activeElement as HTMLAnchorElement,
                      );
                      if (event.key === "ArrowDown") {
                        event.preventDefault();
                        links[(current + 1) % links.length]?.focus();
                      } else if (event.key === "ArrowUp") {
                        event.preventDefault();
                        if (current <= 0) {
                          event.currentTarget
                            .closest("details")
                            ?.querySelector<HTMLElement>("summary")
                            ?.focus();
                        } else {
                          links[current - 1]?.focus();
                        }
                      } else if (event.key === "Home") {
                        event.preventDefault();
                        links[0]?.focus();
                      } else if (event.key === "End") {
                        event.preventDefault();
                        links[links.length - 1]?.focus();
                      }
                    }}
                    className="border-gold ring-hairline bg-paper group-open:animate-in group-open:fade-in-0 group-open:zoom-in-95 absolute top-full left-0 z-50 mt-3 w-56 origin-top-left overflow-hidden rounded-xl border-t-2 shadow-md ring-1 duration-200"
                  >
                    {group.items.map((item) => {
                      const itemActive =
                        toPath(item.href) === pathname &&
                        !item.href.includes("#");
                      return (
                        <Link
                          key={item.href}
                          href={item.href}
                          onClick={() => closeMenus(menusRef.current)}
                          aria-current={itemActive ? "page" : undefined}
                          className={`text-body-sm border-hairline block w-full border-b px-4 py-3 transition-colors last:border-b-0 focus-visible:shadow-none focus-visible:-outline-offset-2 ${
                            itemActive
                              ? "border-l-gold-bright bg-cream/70 text-navy border-l-3 pl-3.5 font-semibold"
                              : "text-ink-muted hover:bg-cream hover:text-navy active:bg-sand/60 focus-visible:bg-cream focus-visible:text-navy font-medium"
                          }`}
                        >
                          {item.label}
                        </Link>
                      );
                    })}
                  </div>
                </details>
              </li>
            );
          })}

          <li className="ml-4">{cta}</li>
        </ul>

        <button
          type="button"
          aria-label="Open menu"
          aria-haspopup="dialog"
          onClick={() => sheetRef.current?.showModal()}
          className={`${iconButton} -mr-2 xl:hidden`}
        >
          <Icon className="size-6">
            <path d="M4 5h16" />
            <path d="M4 12h16" />
            <path d="M4 19h16" />
          </Icon>
        </button>

        {/* A native modal <dialog>: the browser traps focus, inerts the page
            and closes on Escape. A press on the backdrop lands on the dialog
            itself, which has no padding of its own, so that is the only way
            the target can be the dialog. */}
        {/* react-doctor-disable-next-line react-doctor/no-noninteractive-element-interactions -- backdrop tap on a native modal dialog; Escape and the close button are the keyboard paths */}
        <dialog
          ref={sheetRef}
          aria-labelledby={titleId}
          aria-describedby={descriptionId}
          onClick={(event) => {
            const target = event.target as Element;
            if (target === event.currentTarget || target.closest("a")) {
              event.currentTarget.close();
            }
          }}
          className="bg-paper fixed inset-y-0 right-0 left-auto m-0 h-full max-h-none w-full max-w-none translate-x-full overflow-hidden border-0 p-0 opacity-0 shadow-lg transition-[translate,opacity,display,overlay] transition-discrete duration-300 ease-out backdrop:bg-black/0 backdrop:transition-[background-color,display,overlay] backdrop:transition-discrete backdrop:duration-300 open:block open:translate-x-0 open:opacity-100 open:backdrop:bg-black/50 motion-reduce:transition-none motion-reduce:backdrop:transition-none sm:max-w-sm starting:open:translate-x-full starting:open:opacity-0 starting:open:backdrop:bg-black/0"
        >
          <div className="flex h-full flex-col px-5 pt-[max(0.75rem,env(safe-area-inset-top))] pb-[max(2.5rem,env(safe-area-inset-bottom))]">
            <div className="border-hairline flex flex-row items-center justify-between gap-2 border-b pb-3">
              <h2
                id={titleId}
                className="text-eyebrow tracking-masthead text-ink-muted font-semibold uppercase"
              >
                Site menu
              </h2>
              <p id={descriptionId} className="sr-only">
                Chapter pages, how to join, and how to reach us.
              </p>
              <button
                type="button"
                aria-label="Close menu"
                onClick={() => sheetRef.current?.close()}
                className={`${iconButton} -mr-2`}
              >
                <Icon className="size-6">
                  <path d="M18 6 6 18" />
                  <path d="m6 6 12 12" />
                </Icon>
              </button>
            </div>

            {mobileCta}

            <div className="mt-4 min-h-0 flex-1 overflow-y-auto overscroll-contain">
              {groups.map((group) => {
                const groupActive = pathname === group.href;
                return (
                  <div
                    key={group.href}
                    className="border-hairline border-b py-2"
                  >
                    <Link
                      href={group.href}
                      aria-current={groupActive ? "page" : undefined}
                      className={`font-display text-h3 relative flex min-h-11 items-center rounded-lg px-3 py-2.5 font-bold transition-colors ${
                        groupActive
                          ? "bg-cream text-navy after:bg-gold-bright after:absolute after:inset-y-2.5 after:left-0 after:w-1 after:rounded-full"
                          : "text-navy hover:bg-cream active:bg-sand/60"
                      }`}
                    >
                      {group.label}
                    </Link>
                    {group.items.length > 0 && (
                      <ul className="border-hairline mt-1 ml-3 border-l pl-3">
                        {group.items.map((item) => {
                          const itemActive =
                            toPath(item.href) === pathname &&
                            !item.href.includes("#");
                          return (
                            <li key={item.href}>
                              <Link
                                href={item.href}
                                aria-current={itemActive ? "page" : undefined}
                                className={`text-body-sm flex min-h-11 items-center rounded-md px-3 py-2.5 transition-colors ${
                                  itemActive
                                    ? "bg-cream/80 text-navy font-semibold"
                                    : "text-ink-muted hover:bg-cream hover:text-navy active:bg-sand/60 font-medium"
                                }`}
                              >
                                {item.label}
                              </Link>
                            </li>
                          );
                        })}
                      </ul>
                    )}
                  </div>
                );
              })}

              <div className="mt-6 px-3">
                <p className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase">
                  Get in touch
                </p>
                <a
                  href={`mailto:${site.email}`}
                  className="text-navy decoration-gold hover:text-gold-ink active:text-navy-deep text-body-sm mt-1 inline-flex min-h-11 items-center rounded-sm py-2 font-semibold underline decoration-2 underline-offset-4 transition-colors"
                >
                  {site.email}
                </a>
              </div>
            </div>
          </div>
        </dialog>
      </nav>
    </header>
  );
}
