/**
 * Shared skip-to-content link mounted at the top of each route-group shell.
 * High-contrast navy pill with an explicit gold halo so it stays legible even
 * when it overlaps the navy announcement banner.
 */
export function SkipLink({ href = "#content" }: { href?: string }) {
  return (
    <a
      href={href}
      className="focus:bg-navy sr-only focus:not-sr-only focus:fixed focus:top-[max(1rem,env(safe-area-inset-top))] focus:left-[max(1rem,env(safe-area-inset-left))] focus:z-60 focus:inline-flex focus:min-h-11 focus:items-center focus:rounded-md focus:px-5 focus:py-2.5 focus:text-sm focus:font-semibold focus:text-white focus:shadow-[0_0_0_4px_var(--gold-bright),0_10px_24px_rgb(15_31_48/0.28)] focus:outline-2 focus:outline-offset-2 focus:outline-white"
    >
      Skip to content
    </a>
  );
}
