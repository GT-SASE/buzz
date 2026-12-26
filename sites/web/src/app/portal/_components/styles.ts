/**
 * The portal's shared class recipes: white ground, ruled rows, one navy
 * outline a screen. Plain strings with no imports, because the sign-in card and
 * the shell error boundary load on public pages
 * (tests/web/public-bundle.test.ts).
 */

/** Page titles and big numbers: Archivo at its widest and black. */
export const display = "font-display font-bold tabular-nums text-navy-deep";

/** The one title of a page: 28px on phones, 48px on laptops. */
export const pageTitle = `${display} text-[1.75rem] leading-none break-words lg:text-5xl`;

/** A group heading. */
export const sectionTitle = "text-navy-deep text-xl font-extrabold";

/** For a `<ul>` of continuous rows with 1px rules. */
export const ruledList = "divide-sand border-sand divide-y border-y";

/** A side panel: plain, no border. */
export const panel = "bg-cream rounded";

/** A panel with nothing to list. */
export const emptyPanel = "bg-cream rounded px-6 py-10 text-center";

/** A filter, view or period button: pale when `aria-pressed` or `aria-checked`. */
export const choice =
  "min-h-11 rounded px-3.5 text-[0.9375rem] font-bold text-ink-muted hover:bg-cream hover:text-navy aria-checked:bg-dino-pale aria-checked:text-navy aria-checked:font-extrabold aria-pressed:bg-dino-pale aria-pressed:text-navy aria-pressed:font-extrabold motion-safe:active:translate-y-px";

/** The small gold square beside "Check-in open". */
export const openSquare =
  "bg-gold-bright inline-block size-3 shrink-0 shadow-[0_0_0_2px_var(--navy-deep)]";

/** The status pill for what is on now, or yours. */
export const livePill =
  "bg-navy rounded-sm border-transparent font-bold text-white";

/**
 * The Check in button, and only it: gold, navy-edged, a hard shadow, and it
 * sinks when pressed.
 */
export const checkInAction =
  "bg-gold-bright hover:bg-gold border-navy-deep text-navy-deep h-auto min-h-14 w-full rounded border-2 py-4 text-lg font-extrabold shadow-[4px_4px_0_var(--navy-deep)] active:shadow-none motion-safe:active:translate-x-1 motion-safe:active:translate-y-1 focus-visible:outline-[3px] focus-visible:outline-offset-4 focus-visible:outline-navy-deep";

/** A hard shadow with a lift. The new design has it on no other control. */
export const raised =
  "shadow-[4px_4px_0_var(--navy-deep)] transition-[translate,box-shadow,background-color] duration-150 hover:shadow-[7px_7px_0_var(--navy-deep)] active:shadow-none motion-safe:hover:-translate-x-0.5 motion-safe:hover:-translate-y-0.5 motion-safe:active:translate-x-1 motion-safe:active:translate-y-1 focus-visible:outline-[3px] focus-visible:outline-offset-4 focus-visible:outline-navy-deep";

/** A line above a title. The new design has none. */
export const kicker = "text-gold-ink text-body-sm font-bold";
