// Plain markup for the two error boundaries that ship with public pages.
// A boundary's file loads on every page whether or not anything throws, and
// the `Button` it used to render pulls in tailwind-merge, cva and Slot. These
// are its classes resolved by hand. tests/web/public-bundle.test.ts keeps the
// heavy imports out.

/** `Button` (default and outline variants), sized for a boundary panel. */
const errorButton =
  "inline-flex min-h-11 w-full shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full px-6 py-2 text-sm font-bold whitespace-nowrap transition-[color,background-color,transform] active:scale-[0.98] motion-reduce:transform-none sm:w-auto";

export const errorButtonPrimary = `${errorButton} bg-navy text-white hover:bg-navy-deep active:bg-navy-deep`;

export const errorButtonOutline = `${errorButton} border-2 border-navy-deep bg-white text-navy-deep hover:bg-dino-pale active:bg-dino-pale`;
