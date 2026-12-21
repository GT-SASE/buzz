import Link from "next/link";

import { feedUrl, webcalUrl } from "~/lib/events-feed";
import { cn } from "~/lib/utils";

const linkClass =
  "text-navy decoration-gold hover:text-gold-ink inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition";

/**
 * The strip under the /events header: list or month, and the subscribable
 * feed. Plain links all the way down. The view is a page, not client state, so
 * both views prerender, work without JavaScript, and can be shared.
 */
export function EventsToolbar({
  view,
  monthHref,
}: {
  view: "list" | "month";
  /** The month page the "Month" link opens. */
  monthHref: string;
}) {
  const views = [
    { id: "list", label: "List", href: "/events" },
    { id: "month", label: "Month", href: monthHref },
  ] as const;

  return (
    <div className="mb-10 flex flex-wrap items-center justify-between gap-x-8 gap-y-4">
      <nav aria-label="Calendar view">
        <ul
          role="list"
          className="border-hairline bg-cream/70 inline-flex gap-1 rounded-full border p-1"
        >
          {views.map((item) => {
            const current = item.id === view;
            return (
              <li key={item.id}>
                <Link
                  href={item.href}
                  aria-current={current ? "page" : undefined}
                  className={cn(
                    "text-body-sm inline-flex min-h-11 min-w-22 items-center justify-center rounded-full px-5 font-semibold transition",
                    current
                      ? "bg-navy text-white shadow-xs"
                      : "text-navy hover:bg-paper/80",
                  )}
                >
                  {item.label}
                </Link>
              </li>
            );
          })}
        </ul>
      </nav>

      <div className="text-ink-muted text-body-sm flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="text-eyebrow tracking-caps font-semibold uppercase">
          Subscribe
        </span>
        <a href={webcalUrl} className={linkClass}>
          Calendar app
          <span className="sr-only"> (subscribes to SASE GT events)</span>
        </a>
        <span aria-hidden="true" className="text-hairline select-none">
          /
        </span>
        <a href={feedUrl} className={linkClass}>
          Feed link (.ics)
          <span className="sr-only"> (SASE GT events calendar feed)</span>
        </a>
      </div>
    </div>
  );
}
