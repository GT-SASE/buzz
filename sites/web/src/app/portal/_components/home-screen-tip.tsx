import { ChevronDown } from "lucide-react";

/** How to install the portal (manifest.ts). Phones only, and gone once installed. */
export function HomeScreenTip() {
  return (
    <details className="group border-sand border-y lg:hidden [@media(display-mode:standalone)]:hidden">
      <summary className="text-navy-deep flex min-h-14 cursor-pointer list-none items-center justify-between gap-4 px-1 font-extrabold [&::-webkit-details-marker]:hidden">
        Add to your home screen
        <ChevronDown
          aria-hidden="true"
          className="size-5 shrink-0 group-open:rotate-180"
        />
      </summary>
      <ul className="text-ink-muted grid gap-1 px-1 pb-4 text-sm">
        <li>iPhone: in Safari, tap Share, then Add to Home Screen.</li>
        <li>Android: in Chrome, open the menu, then Add to Home screen.</li>
      </ul>
    </details>
  );
}
