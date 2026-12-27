/** How to install the portal (manifest.ts). Phones only, and gone once installed. */
export function HomeScreenTip() {
  return (
    <details className="border-sand border-y lg:hidden [@media(display-mode:standalone)]:hidden">
      <summary className="text-navy-deep flex min-h-14 cursor-pointer items-center px-1 font-extrabold">
        Add to your home screen
      </summary>
      <ul className="text-ink-muted grid gap-1 px-1 pb-4 text-sm">
        <li>iPhone: in Safari, tap Share, then Add to Home Screen.</li>
        <li>Android: in Chrome, open the menu, then Add to Home screen.</li>
      </ul>
    </details>
  );
}
