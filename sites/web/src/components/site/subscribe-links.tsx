import { feedUrl, webcalUrl } from "~/lib/events-feed";

const linkClass =
  "border-navy-deep bg-navy-deep hover:text-navy-deep active:bg-navy inline-flex min-h-12 items-center justify-center rounded-full border-2 px-3 py-2 text-center text-[0.9375rem] font-bold text-white transition-[background-color,color,scale] duration-150 hover:bg-white active:text-white motion-safe:active:scale-[0.98] sm:px-6 sm:text-base";

/** The subscribable feed, as two buttons on the gold band. */
export function SubscribeLinks() {
  return (
    <div className="mt-5">
      <p className="text-eyebrow tracking-caps font-semibold uppercase">
        Subscribe
      </p>
      <div className="mt-2 grid grid-cols-2 gap-2 sm:flex sm:flex-wrap">
        <a href={webcalUrl} className={linkClass}>
          Calendar app
          <span className="sr-only"> (subscribes to SASE GT events)</span>
        </a>
        <a href={feedUrl} className={linkClass}>
          Feed link (.ics)
          <span className="sr-only"> (SASE GT events calendar feed)</span>
        </a>
      </div>
    </div>
  );
}
