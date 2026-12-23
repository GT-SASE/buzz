import { feedUrl, webcalUrl } from "~/lib/events-feed";

const linkClass =
  "text-navy decoration-gold hover:text-gold-ink inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition";

/** The strip above the calendar: the subscribable feed. */
export function SubscribeLinks() {
  return (
    <div className="text-ink-muted text-body-sm mb-10 flex flex-wrap items-center gap-x-4 gap-y-1">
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
  );
}
