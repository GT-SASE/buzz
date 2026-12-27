import { X } from "lucide-react";
import Link from "next/link";

import { InlineScript } from "~/components/site/inline-script";
import {
  ANNOUNCEMENT_ELEMENT_ID,
  announcementScript,
  type Announcement,
} from "~/lib/announcement";

const linkClass =
  "text-gold-bright hover:text-white active:text-white/85 rounded-sm font-semibold underline decoration-2 underline-offset-4 transition-colors";

/**
 * The officers' site-wide notice, above the nav on every public page.
 *
 * Server markup, with one tiny client part to run the script. It is in the prerendered HTML,
 * which keeps it from shifting the page when it arrives. Dismissal is the
 * inline script below the banner: it runs before the first paint, so a visitor
 * who already dismissed this version never sees it flash and nothing moves.
 * `suppressHydrationWarning` covers the attributes that script sets.
 */
export function AnnouncementBanner({
  announcement,
}: {
  announcement: Announcement;
}) {
  const { message, link, version } = announcement;

  return (
    <>
      <section
        id={ANNOUNCEMENT_ELEMENT_ID}
        aria-label="Announcement"
        data-version={version}
        suppressHydrationWarning
        className="bg-navy-deep text-white"
      >
        <div className="max-w-chrome mx-auto flex items-start gap-3 px-5 sm:items-center sm:px-6">
          <p className="text-body-sm min-w-0 flex-1 py-3 leading-snug wrap-anywhere">
            {message}
            {link && (
              <>
                {" "}
                {link.href.startsWith("/") ? (
                  <Link href={link.href} className={linkClass}>
                    {link.label}
                  </Link>
                ) : (
                  <a
                    href={link.href}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={linkClass}
                  >
                    {link.label}
                    <span className="sr-only"> (opens in a new tab)</span>
                  </a>
                )}
              </>
            )}
          </p>
          <button
            type="button"
            data-dismiss
            hidden
            suppressHydrationWarning
            aria-label="Dismiss announcement"
            className="hover:bg-navy -mr-3 inline-flex size-11 shrink-0 items-center justify-center rounded-md text-white/80 transition-colors hover:text-white active:bg-white/10"
          >
            <X aria-hidden="true" className="size-4" />
          </button>
        </div>
      </section>
      <InlineScript code={announcementScript} />
    </>
  );
}
