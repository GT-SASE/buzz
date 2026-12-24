import type { Metadata } from "next";

import { eventPagePath } from "~/app/portal/_lib/paths";
import { site } from "~/data/site";
import { localDateKey } from "~/lib/event-time";

/**
 * Share image served by `app/opengraph-image.tsx`. A page that sets its own
 * `openGraph` object replaces the layout's resolved tags, so the file-based
 * image never reaches the document unless this URL is set explicitly.
 * Absolute: link-preview crawlers do not resolve a relative image path.
 * Bump `v` when the card changes: previews cache by image URL.
 */
export const shareImage = {
  url: `${site.url}/opengraph-image?v=2`,
  width: 1200,
  height: 630,
  alt: `${site.name} — ${site.tagline}`,
  type: "image/png",
} as const;

/**
 * Per-page metadata. `title` is the full document title. It is absolute so the
 * root layout's portal suffix (`%s · GT SASE`) stays off the public pages, and
 * the same string is used for the Open Graph and Twitter titles.
 *
 * `path` is the route, leading slash, no trailing slash ("/board", "/" for home).
 */
export function pageMetadata({
  title,
  description,
  path,
  image = shareImage,
}: {
  title: string;
  description: string;
  path: string;
  /** This page's own share card, when it has one. Defaults to the chapter's. */
  image?: {
    url: string;
    width: number;
    height: number;
    alt: string;
    type: string;
  };
}): Metadata {
  const url = path === "/" ? site.url : `${site.url}${path}`;

  return {
    title: { absolute: title },
    description,
    alternates: { canonical: url },
    openGraph: {
      title,
      description,
      url,
      siteName: site.name,
      locale: "en_US",
      type: "website",
      images: [image],
    },
    twitter: {
      card: "summary_large_image",
      title,
      description,
      images: [image.url],
    },
  };
}

/**
 * Google Search Console HTML-tag verification. Pass
 * `NEXT_PUBLIC_GOOGLE_SITE_VERIFICATION`. An empty value emits no tag.
 */
export function googleSiteVerification(
  token: string | undefined,
): Metadata["verification"] {
  if (!token) return undefined;
  return { google: token };
}

/** Cuts copy to `length` characters, ending in an ellipsis, for a tag or a card. */
export function clipText(text: string, length: number) {
  return text.length > length
    ? `${text.slice(0, length - 1).trimEnd()}…`
    : text;
}

/** Serialises JSON-LD for a <script type="application/ld+json"> tag. */
export function jsonLd(data: Record<string, unknown>) {
  // `<` is escaped so a stray "</script>" inside chapter copy cannot close the
  // tag early; JSON.stringify alone does not protect against that.
  return { __html: JSON.stringify(data).replace(/</g, "\\u003c") };
}

/** The chapter itself. Rendered once on a public page, beside its footer. */
export function organizationSchema(socials: readonly { href: string }[]) {
  return {
    "@context": "https://schema.org",
    "@type": "CollegeOrStudentOrganization",
    "@id": `${site.url}/#organization`,
    name: site.name,
    alternateName: ["GT SASE", site.name, site.shortName, site.tagline],
    url: site.url,
    email: site.email,
    description: site.description,
    parentOrganization: {
      "@type": "Organization",
      name: "Society of Asian Scientists and Engineers",
      url: site.parentOrganization,
    },
    memberOf: {
      "@type": "CollegeOrUniversity",
      name: "Georgia Institute of Technology",
      url: "https://www.gatech.edu/",
    },
    address: {
      "@type": "PostalAddress",
      addressLocality: site.locality,
      addressRegion: site.region,
      addressCountry: "US",
    },
    sameAs: socials.map((social) => social.href),
  };
}

/**
 * One chapter event.
 *
 * `startsAt` is a real instant, so it is emitted as a fully qualified ISO 8601
 * string with its offset. A date-only listing (`reminder`) has no real time:
 * its stored hour means nothing, so it is emitted as the chapter-local day,
 * the same day the cards, the month grid and the .ics feed put it on.
 *
 * Location and description are omitted rather than defaulted when the officer
 * left them blank. A placeholder like "Location announced on Instagram" is fine
 * on a card, but asserting it as a venue name in structured data would have
 * search engines index it as the event's actual place — alongside a postal
 * address that is real.
 */
export function eventSchema(event: {
  id?: string;
  title: string;
  startsAt: Date;
  location: string | null;
  description: string | null;
  /** Campus listing with a date and no time. */
  reminder?: boolean;
  /** Absolute URL of the event's share card. */
  image?: string;
}) {
  return {
    "@context": "https://schema.org",
    "@type": "Event",
    ...(event.id
      ? {
          "@id": `${site.url}${eventPagePath(event.id)}`,
          url: `${site.url}${eventPagePath(event.id)}`,
        }
      : {}),
    name: event.title,
    startDate: event.reminder
      ? localDateKey(event.startsAt)
      : event.startsAt.toISOString(),
    ...(event.image ? { image: event.image } : {}),
    ...(event.description ? { description: event.description } : {}),
    eventAttendanceMode: "https://schema.org/OfflineEventAttendanceMode",
    eventStatus: "https://schema.org/EventScheduled",
    organizer: { "@id": `${site.url}/#organization` },
    ...(event.location
      ? {
          location: {
            "@type": "Place",
            name: event.location,
            address: {
              "@type": "PostalAddress",
              addressLocality: site.locality,
              addressRegion: site.region,
              addressCountry: "US",
            },
          },
        }
      : {}),
    isAccessibleForFree: true,
  };
}

/** Trail for an interior page. Home is implicit as the first crumb. */
export function breadcrumbSchema(label: string, path: string) {
  return {
    "@context": "https://schema.org",
    "@type": "BreadcrumbList",
    itemListElement: [
      {
        "@type": "ListItem",
        position: 1,
        name: "Home",
        item: site.url,
      },
      {
        "@type": "ListItem",
        position: 2,
        name: label,
        item: `${site.url}${path}`,
      },
    ],
  };
}

/** Question and answer pairs for a FAQPage. Answers are plain text. */
export function faqSchema(items: readonly { q: string; a: string }[]) {
  return {
    "@context": "https://schema.org",
    "@type": "FAQPage",
    mainEntity: items.map((item) => ({
      "@type": "Question",
      name: item.q,
      acceptedAnswer: { "@type": "Answer", text: item.a },
    })),
  };
}
