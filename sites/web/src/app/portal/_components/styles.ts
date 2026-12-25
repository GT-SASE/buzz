/**
 * The portal's shared class recipes: the calm cut of the site's poster style.
 * Plain strings with no imports, because the sign-in card and the shell error
 * boundary load on public pages (tests/web/public-bundle.test.ts).
 */

/**
 * For what can be pressed: a hard navy shadow, a lift on hover, a sink on
 * press. The portal's copy of `raised` in components/site/home-sections.tsx.
 */
export const raised =
  "shadow-[4px_4px_0_var(--navy-deep)] transition-[translate,box-shadow,background-color] duration-150 hover:shadow-[7px_7px_0_var(--navy-deep)] active:shadow-none motion-safe:hover:-translate-x-0.5 motion-safe:hover:-translate-y-0.5 motion-safe:active:translate-x-1 motion-safe:active:translate-y-1 focus-visible:outline-[3px] focus-visible:outline-offset-4 focus-visible:outline-navy-deep";

/** The status pill for what is on now, or yours: solid gold everywhere. */
export const livePill =
  "bg-gold-bright text-navy-deep border-transparent font-bold";

/** A navy-edged panel. */
export const panel = "border-navy-deep rounded-[1.125rem] border-2 bg-white";

/** A panel with nothing in it yet. */
export const emptyPanel =
  "border-navy-deep rounded-[1.125rem] border-2 border-dashed bg-white px-6 py-10 text-center";

/** Sized against the nearest `@container`, so a long word never overflows. */
export const pageTitle =
  "font-poster text-navy-deep text-[clamp(2rem,11cqi,4rem)] leading-[0.9] break-words";

export const sectionTitle =
  "text-navy-deep text-lg font-extrabold tracking-tight";

/** The small gold line above a title. */
export const kicker = "text-gold-ink text-body-sm font-bold";

/** The one loud control: gold, navy-edged, and it sinks when pressed. */
export const checkInAction = `bg-gold-bright hover:bg-gold border-navy-deep text-navy-deep h-auto min-h-14 w-full border-2 py-4 text-lg font-extrabold ${raised}`;
