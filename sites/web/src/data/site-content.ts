/**
 * The public pages' text that officers edit, read from buzz_site_content. A
 * section nobody has saved shows the text in the code, so these modules stay the
 * defaults and the build needs no database.
 */
import "server-only";

import { fromJson, toJson, type JsonValue } from "@bufbuild/protobuf";
import { unstable_cache } from "next/cache";

import { pool } from "@buzz/auth/db";
import {
  FaqContentSchema,
  GalleryContentSchema,
  LinksContentSchema,
  ProgramsContentSchema,
  SponsorsContentSchema,
  SponsorTiersContentSchema,
} from "@buzz/contract/gen/buzz/v1/site_content_pb";
import { committeeDiscordHref } from "~/data/committees";
import { programs, sponsorTiers } from "~/data/content";
import { faqs } from "~/data/faq";
import { seattlePhotos } from "~/data/photos-seattle";
import { site } from "~/data/site";
import { sponsorPacket, sponsors, type Sponsor } from "~/data/sponsors";
import {
  httpsHref,
  isGalleryPhoto,
  isSponsorLogo,
  packetHref,
  type SiteSection,
  type SiteSections,
} from "~/lib/site-content";

export const SITE_CONTENT_TAG = "site-content";

/** What each section shows until an officer saves it, and what its form starts from. */
export const siteContentDefaults: SiteSections = {
  faq: { items: faqs.map((faq) => ({ ...faq })) },
  sponsorTiers: { tiers: sponsorTiers },
  sponsors: {
    sponsors: sponsors.map((sponsor) => ({
      name: sponsor.name,
      logo: sponsor.logo,
      href: sponsor.href ?? "",
    })),
    packet: sponsorPacket?.href ?? "",
  },
  links: {
    socials: site.socials.map((social) => ({ ...social })),
    committeeDiscord: committeeDiscordHref,
  },
  programs: {
    programs: programs.map(({ slug, body, detail }) => ({
      slug,
      body,
      detail,
    })),
  },
  gallery: {
    heading: "Seattle, October 2026.",
    lead: "",
    photos: seattlePhotos.map(({ path, alt }) => ({ src: path, alt })),
  },
};

// Throws on a database error: unstable_cache does not store a throw, so one
// transient failure is not served for the whole revalidate window.
async function fetchSection(section: SiteSection): Promise<unknown> {
  if (!process.env.DATABASE_URL) return null;
  // Every save is a row; the newest one is live.
  const { rows } = await pool.query<{ content: unknown }>(
    `select content
     from buzz_site_content
     where section = $1
     order by version desc
     limit 1`,
    [section],
  );
  return rows[0]?.content ?? null;
}

const loadSection = unstable_cache(fetchSection, [SITE_CONTENT_TAG, "v1"], {
  tags: [SITE_CONTENT_TAG],
  revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
});

/** PostgreSQL's code for a relation that does not exist. */
const UNDEFINED_TABLE = "42P01";

const schemas = {
  faq: FaqContentSchema,
  sponsorTiers: SponsorTiersContentSchema,
  sponsors: SponsorsContentSchema,
  links: LinksContentSchema,
  programs: ProgramsContentSchema,
  gallery: GalleryContentSchema,
} as const;

const unreadable = new Set<SiteSection>();

/**
 * A stored document in its section's shape, read the way Go reads it: a field
 * the row lacks has its empty value, and one this release does not know is
 * dropped. A row of another shape answers null, so a page never throws on it.
 */
function decode<K extends SiteSection>(
  section: K,
  row: unknown,
): SiteSections[K] | null {
  const schema = schemas[section];
  try {
    const message = fromJson(schema, row as JsonValue, {
      ignoreUnknownFields: true,
    });
    return toJson(schema, message, {
      alwaysEmitImplicit: true,
    }) as unknown as SiteSections[K];
  } catch (error) {
    if (!unreadable.has(section)) {
      unreadable.add(section);
      console.error(
        `site content: the stored ${section} section cannot be read, so the site shows the text built into it`,
        error,
      );
    }
    return null;
  }
}

/**
 * A section as an officer saved it, or the code's text when none has. A database
 * error throws, so Next keeps the last good page. The one exception is a missing
 * table: the web builds beside the backend build that creates it, and a preview
 * shares production's database and never migrates, so nothing can have been
 * saved there. That answer is not cached: the throw never leaves the cache.
 */
async function read<K extends SiteSection>(
  section: K,
): Promise<SiteSections[K]> {
  try {
    const row = await loadSection(section);
    const saved = row === null ? null : decode(section, row);
    return saved ?? siteContentDefaults[section];
  } catch (error) {
    if ((error as { code?: unknown } | null)?.code === UNDEFINED_TABLE) {
      return siteContentDefaults[section];
    }
    throw error;
  }
}

export async function getFaqs() {
  return (await read("faq")).items;
}

export async function getSponsorTiers() {
  return (await read("sponsorTiers")).tiers;
}

export async function getSponsors() {
  const saved = await read("sponsors");
  const href = packetHref(saved.packet);
  const list: Sponsor[] = saved.sponsors
    .filter((sponsor) => isSponsorLogo(sponsor.logo))
    .map((sponsor) => ({
      name: sponsor.name,
      logo: sponsor.logo,
      href: httpsHref(sponsor.href) || undefined,
    }));
  return { sponsors: list, packet: href ? { href } : null };
}

export async function getLinks() {
  const saved = await read("links");
  const socials = saved.socials.filter((social) => httpsHref(social.href));
  const byId = (id: string) => socials.find((social) => social.id === id);
  return {
    socials,
    instagram: byId("instagram"),
    discord: byId("discord"),
    engage: byId("engage"),
    committeeDiscord: httpsHref(saved.committeeDiscord),
  };
}

/** The programs the code names and orders, with the officers' text. */
export async function getPrograms() {
  const saved = new Map(
    (await read("programs")).programs.map((text) => [text.slug, text]),
  );
  return programs.map((program) => {
    const text = saved.get(program.slug);
    // An empty text is one the row does not hold: Go stores none.
    return {
      ...program,
      body: text?.body.length ? text.body : program.body,
      detail: text?.detail.length ? text.detail : program.detail,
    };
  });
}

/** The photos that ship with the site keep their build-time size and blur. */
const bundled = new Map(
  seattlePhotos.map((photo) => [photo.path as string, photo.src]),
);

export async function getGallery() {
  const { heading, lead, photos } = await read("gallery");
  return {
    heading,
    lead,
    photos: photos
      .filter((photo) => isGalleryPhoto(photo.src))
      .map(({ src, alt }) => ({ src: bundled.get(src) ?? src, alt })),
  };
}
