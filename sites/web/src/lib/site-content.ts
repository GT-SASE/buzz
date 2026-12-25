/**
 * The public pages' text that officers edit: each section's shape as it is
 * stored (protojson of the messages in buzz/v1/site_content.proto), the limits
 * Go holds it to, and the checks a link or a picture passes again before a page
 * renders it. No `server-only` import: the officer's forms read it too.
 */

export type FaqItem = {
  id: string;
  q: string;
  a: string;
  /** Which heading on /faq: "joining" or "chapter". */
  group: string;
  onJoin: boolean;
};
export type SponsorTier = { tier: string; amount: string; perks: string[] };
export type SponsorRow = { name: string; logo: string; href: string };
export type SocialLink = { id: string; label: string; href: string };
export type ProgramText = { slug: string; body: string; detail: string };
export type GalleryImage = { src: string; alt: string };

export type SiteSections = {
  faq: { items: FaqItem[] };
  sponsorTiers: { tiers: SponsorTier[] };
  sponsors: { sponsors: SponsorRow[]; packet: string };
  links: { socials: SocialLink[]; committeeDiscord: string };
  programs: { programs: ProgramText[] };
  gallery: { heading: string; lead: string; photos: GalleryImage[] };
};

export type SiteSection = keyof SiteSections;

/** The same numbers as sites/backend/internal/rpc/sitecontent. */
export const SITE_LIMITS = {
  questions: 40,
  question: 200,
  answer: 2000,
  tiers: 8,
  tier: 60,
  amount: 40,
  perks: 12,
  perk: 200,
  sponsors: 60,
  sponsorName: 80,
  links: 12,
  linkLabel: 40,
  programBody: 400,
  programDetail: 1000,
  photos: 30,
  heading: 80,
  lead: 300,
  alt: 200,
  href: 500,
} as const;

const UPLOADED = /^\/page-image\/[A-Za-z0-9-]{1,64}$/;
const SPONSOR_FILE =
  /^\/sponsors\/[A-Za-z0-9._-]{1,80}\.(png|webp|svg|jpg|jpeg)$/;
const SPONSOR_PDF = /^\/sponsors\/[A-Za-z0-9._-]{1,80}\.pdf$/;
const PHOTO_FILE = /^\/photos\/[A-Za-z0-9._-]{1,80}\.(png|webp|jpg|jpeg)$/;

export const isUploadedImage = (src: string) => UPLOADED.test(src);
export const isSponsorLogo = (src: string) =>
  UPLOADED.test(src) || SPONSOR_FILE.test(src);
export const isGalleryPhoto = (src: string) =>
  UPLOADED.test(src) || PHOTO_FILE.test(src);

/** `href` when it is an https address with no user name in it, else "". */
export function httpsHref(href: string): string {
  if (!href.startsWith("https://")) return "";
  try {
    const { username, password } = new URL(href);
    return username || password ? "" : href;
  } catch {
    return "";
  }
}

/** The sponsorship packet: a PDF under /sponsors/ or an https address, else "". */
export const packetHref = (href: string) =>
  SPONSOR_PDF.test(href) ? href : httpsHref(href);
