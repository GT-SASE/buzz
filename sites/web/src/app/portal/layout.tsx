import type { Metadata } from "next";

import { SkipLink } from "~/components/site/skip-link";

export const metadata: Metadata = {
  title: { default: "Member portal", template: "%s · GT SASE" },
  // robots.txt only asks crawlers not to fetch these; this asks them not to
  // index one they reached some other way. Both are needed.
  robots: { index: false, follow: false },
};

/**
 * No session read here, so /portal/signin can be prerendered and served from
 * the CDN. The session-dependent chrome lives in `(member)/layout.tsx`.
 */
export default function PortalLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <>
      <SkipLink />
      {children}
    </>
  );
}
