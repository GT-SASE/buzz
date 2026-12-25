import { AnnouncementSlot } from "~/components/site/announcement-slot";
import { SiteFooterSlot } from "~/components/site/site-footer-slot";
import { SiteNav } from "~/components/site/site-nav";
import { SkipLink } from "~/components/site/skip-link";

/** Public chrome: everything outside /portal and /api. */
export const dynamic = "force-static";

export default function MarketingLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <>
      {/* The mobile sheet is a modal <dialog>: it moves focus and marks the
          page inert while open, so skipping into content the overlay covers
          cannot strand focus. */}
      <SkipLink />
      {/* The officers' notice sits above the nav, in the prerendered HTML. */}
      <AnnouncementSlot />
      <SiteNav />
      {/* tabIndex makes the skip link actually move focus in Safari. The global
          :focus-visible ring is two properties, so both have to go or the whole
          page picks up a gold halo on skip. */}
      <main
        id="content"
        tabIndex={-1}
        className="flex-1 focus:shadow-none focus:outline-none"
      >
        {children}
      </main>
      <SiteFooterSlot />
    </>
  );
}
