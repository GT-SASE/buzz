import Link from "next/link";

import { Wordmark } from "~/components/site";

/** Signed-out visitors (sign-in, check-in) get a bare header, no menu. */
export function SignedOutHeader() {
  return (
    <header className="border-navy-deep sticky top-0 z-40 border-b-2 bg-white pt-[env(safe-area-inset-top)]">
      <div className="max-w-content mx-auto flex items-center justify-between gap-4 px-5 py-3 sm:gap-6 sm:px-6 sm:py-4">
        <Link
          href="/"
          className="inline-flex min-h-11 shrink-0 items-center rounded-md"
        >
          <Wordmark tone="dark" />
        </Link>
        <Link
          href="/"
          className="text-navy-deep hover:bg-dino-pale active:bg-dino-pale text-body-sm inline-flex min-h-11 items-center rounded-full px-3 py-2 font-bold transition-colors"
        >
          Back to site
        </Link>
      </div>
    </header>
  );
}
