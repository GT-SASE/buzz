import {
  Button,
  ClosingBand,
  FactList,
  JumpPills,
  PageHeader,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { inlineLink, mainSheet, sheet } from "~/components/site/layout";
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

const meetingRows = [
  { term: "Cadence", detail: meeting.cadence },
  { term: "Day", detail: meeting.day },
  { term: "Time", detail: meeting.time },
  { term: "Where", detail: meeting.location },
];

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
        body="Pick the section that fits you. Messages go to the executive board."
        actions={
          <JumpPills
            label="Jump to contact section"
            links={audienceLinks}
            className="mt-5"
          />
        }
      />

      <Section
        id="prospective"
        eyebrow="Prospective members"
        title="Start at a general body meeting."
        lead="You do not need to be a member to attend. Membership is free, with no application and no major requirement."
        layout="split"
      >
        <div className={cn(mainSheet, "p-6 sm:p-8")}>
          <div className="flex flex-wrap items-center gap-3">
            <h3 className={cardTitle}>General body meetings</h3>
            <ChannelBadge>{meeting.cadence}</ChannelBadge>
          </div>

          <div className="mt-5">
            <FactList facts={meetingRows} />
          </div>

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
              Room changes, project team channels, ride shares to conferences,
              and quick questions for the board.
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
              A weekly digest of events, corporate info sessions, and internship
              postings. Email the chapter inbox to be added, or sign up at any
              general body meeting.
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
        body="Info sessions, technical workshops, resume book access, and named sponsorship of a signature event. Email the chapter and the external vice president will reply."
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
        <p className="text-body-sm w-full">
          Direct inbox:{" "}
          <a
            href={`mailto:${site.email}`}
            className={cn(
              inlineLink,
              "decoration-navy-deep inline-flex min-h-11 items-center",
            )}
          >
            {site.email}
          </a>
        </p>
      </ClosingBand>
    </>
  );
}
