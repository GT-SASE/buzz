import {
  NotFoundBody,
  notFoundMetadata,
} from "~/components/site/not-found-body";
import { SiteFooterSlot } from "~/components/site/site-footer-slot";
import { SiteNav } from "~/components/site/site-nav";
import { SkipLink } from "~/components/site/skip-link";

export const metadata = notFoundMetadata;

/**
 * Global 404 for URLs that match no route, so it runs under the root layout
 * alone and mounts the public chrome itself. A notFound() thrown inside
 * (marketing) renders (marketing)/not-found.tsx instead.
 */
export default function NotFound() {
  return (
    <>
      <SkipLink />
      <SiteNav />
      <main
        id="content"
        tabIndex={-1}
        className="flex-1 focus:shadow-none focus:outline-none"
      >
        <NotFoundBody />
      </main>
      <SiteFooterSlot dino={false} />
    </>
  );
}
