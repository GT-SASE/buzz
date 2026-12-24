/**
 * Who sponsors the chapter, and the sponsorship packet: the defaults, until an
 * officer saves their own in the portal (data/site-content.ts). Pure data.
 *
 * With no sponsors /sponsors invites the first partner, and with no packet
 * every packet link opens an email to the chapter inbox instead.
 */

import { site } from "~/data/site";

export type Sponsor = {
  name: string;
  /** An uploaded image (`/page-image/{id}`) or a file under `/sponsors/`. */
  logo: string;
  /** The partner's own site, if it should link there. */
  href?: string;
};

export type SponsorPacket = {
  /** A PDF under `/sponsors/` in `public`, or an https address. */
  href: string;
};

export const sponsors: readonly Sponsor[] = [];

export const sponsorPacket: SponsorPacket | null = null;

/**
 * The link every "sponsorship packet" call to action shares: the PDF once there
 * is one, an email request until then.
 */
export function packetAction(packet: SponsorPacket | null = sponsorPacket) {
  if (packet) {
    return {
      label: "Download the sponsorship packet",
      href: packet.href,
      external: true,
    };
  }
  return {
    label: "Request the sponsorship packet",
    href: `mailto:${site.email}?subject=${encodeURIComponent("Sponsorship packet")}`,
    external: false,
  };
}
