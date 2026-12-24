import {
  Button,
  ClosingBand,
  JumpPills,
  PageHeader,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, sheet } from "~/components/site/layout";
import { meeting } from "~/data/content";
import { site } from "~/data/site";
import { getLinks, getSponsors, getSponsorTiers } from "~/data/site-content";
import { packetAction } from "~/data/sponsors";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Contact | SASE at Georgia Tech",
    description:
      "How to reach SASE at Georgia Tech: general body meetings for prospective members, Discord, the mailing list, and sponsorship contacts for companies.",
    path: "/contact",
  }),
);

const mailingListHref = `mailto:${site.email}?subject=${encodeURIComponent("Mailing list")}`;

const cardTitle = "text-2xl leading-tight font-black tracking-tight";

function ChannelBadge({ children }: { children: React.ReactNode }) {
  return (
    <span className="bg-gold-bright text-navy-deep text-eyebrow tracking-caps rounded-full px-3 py-1 font-bold uppercase">
      {children}
    </span>
  );
}

const audienceLinks = [
  { href: "#prospective", label: "Prospective members" },
  { href: "#members", label: "Current members" },
  { href: "#partners", label: "Corporate partners" },
] as const;

export default async function ContactPage() {
  const [{ instagram, discord }, sponsorship, tiers] = await Promise.all([
    getLinks(),
    getSponsors(),
    getSponsorTiers(),
  ]);
  const packet = packetAction(sponsorship.packet);

  return (
    <>
      <JsonLd data={breadcrumbSchema("Contact", "/contact")} />
      <PageHeader
        title="Contact the chapter."
        actions={
          <JumpPills label="Jump to contact section" links={audienceLinks} />
        }
      />

      <Section
        id="prospective"
        eyebrow="Prospective members"
        title="Start at a general body meeting."
        layout="split"
      >
        <div className={cn(mainSheet, "p-6 sm:p-8")}>
          <div className="flex flex-wrap items-center gap-3">
            <h3 className={cardTitle}>General body meetings</h3>
            <ChannelBadge>{meeting.cadence}</ChannelBadge>
          </div>

          <p className="text-body mt-4">{meeting.summary}</p>

          <div className="mt-7 flex flex-col gap-3 sm:flex-row sm:flex-wrap">
            <Button href="/events" className="w-full justify-center sm:w-auto">
              Upcoming events
            </Button>
            {instagram && (
              <Button
                href={instagram.href}
                variant="frame"
                external
                className="w-full justify-center sm:w-auto"
              >
                Follow on {instagram.label}
              </Button>
            )}
          </div>
        </div>
      </Section>

      <Section
        id="members"
        tone="pale"
        eyebrow="Current members"
        title="Discord and email."
      >
        <div className="grid gap-5 md:grid-cols-2">
          <div className={cn(sheet, "flex flex-col p-6 sm:p-8")}>
            <div className="flex flex-wrap items-center gap-3">
              <h3 className={cardTitle}>Discord</h3>
              <ChannelBadge>Fastest reply</ChannelBadge>
            </div>
            <p className="text-body mt-4">
              Room changes and quick questions for the board.
            </p>
            {discord && (
              <p className="mt-auto pt-5">
                <TextLink
                  href={discord.href}
                  external
                  className="text-navy-deep font-bold"
                >
                  Open the server
                </TextLink>
              </p>
            )}
          </div>

          <div className={cn(sheet, "flex flex-col p-6 sm:p-8")}>
            <div className="flex flex-wrap items-center gap-3">
              <h3 className={cardTitle}>Mailing list</h3>
              <ChannelBadge>Weekly digest</ChannelBadge>
            </div>
            <p className="text-body mt-4">
              Events, info sessions, and internship postings. Email us to be
              added, or sign up at a general body meeting.
            </p>
            <p className="mt-auto pt-5">
              <TextLink
                href={mailingListHref}
                className="text-navy-deep font-bold break-all"
              >
                Email {site.email}
              </TextLink>
            </p>
          </div>
        </div>
      </Section>

      <ClosingBand
        id="partners"
        eyebrow="Corporate partners"
        title="Recruit from this chapter."
        stacked
      >
        <Button href={packet.href} external={packet.external}>
          {packet.label}
        </Button>
        {tiers.length > 0 && (
          <Button href="/sponsors" variant="frame" className="bg-white">
            See the tiers
          </Button>
        )}
      </ClosingBand>
    </>
  );
}
