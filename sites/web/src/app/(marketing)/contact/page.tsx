import {
  Button,
  Card,
  CtaPanel,
  PageHeader,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { Badge } from "~/components/ui/badge";
import { meeting } from "~/data/content";
import { discord, instagram, site } from "~/data/site";
import { packetAction } from "~/data/sponsors";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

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

const packet = packetAction();
const mailingListHref = `mailto:${site.email}?subject=${encodeURIComponent("Mailing list")}`;

function ChannelBadge({ children }: { children: React.ReactNode }) {
  return (
    <Badge variant="secondary" className="text-eyebrow tracking-caps uppercase">
      {children}
    </Badge>
  );
}

const audienceLinks = [
  { href: "#prospective", label: "Prospective members" },
  { href: "#members", label: "Current members" },
  { href: "#partners", label: "Corporate partners" },
] as const;

export default function ContactPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("Contact", "/contact")} />
      <PageHeader
        title="Reach the chapter."
        body="Three ways in, depending on who you are. Everything here goes to the executive board."
      />

      <div className="px-5 sm:px-6">
        <nav
          aria-label="Jump to contact section"
          className="max-w-content mx-auto flex flex-wrap gap-x-6 gap-y-2 pb-2"
        >
          {audienceLinks.map((item) => (
            <a
              key={item.href}
              href={item.href}
              className="text-navy decoration-gold hover:text-gold-ink text-body-sm inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition"
            >
              {item.label}
            </a>
          ))}
        </nav>
      </div>

      <Section
        id="prospective"
        eyebrow="Prospective members"
        title="Start at a general body meeting."
        lead="Nothing is required to attend. Membership is free, there is no application, and there is no major requirement. Come once and decide from there."
        layout="split"
      >
        <Card>
          <div className="flex flex-wrap items-center gap-4">
            <h3 className="font-display text-navy text-h3 font-bold">
              General body meetings
            </h3>
            <ChannelBadge>{meeting.cadence}</ChannelBadge>
          </div>

          <dl className="border-hairline mt-6 border-b">
            {meetingRows.map((row) => (
              <div
                key={row.term}
                className="border-hairline grid gap-y-1 border-t py-4 sm:grid-cols-[8rem_1fr] sm:gap-x-8"
              >
                <dt className="text-eyebrow tracking-masthead text-ink-muted pt-0.5 font-semibold uppercase">
                  {row.term}
                </dt>
                <dd className="text-ink text-body">{row.detail}</dd>
              </div>
            ))}
          </dl>

          <div className="mt-8 flex flex-col items-start gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8">
            <Button
              href="/events"
              variant="primary"
              className="w-full justify-center sm:w-auto"
            >
              Upcoming events
            </Button>
            {instagram && (
              <Button href={instagram.href} variant="outline" external>
                Follow on {instagram.label}
              </Button>
            )}
          </div>
        </Card>
      </Section>

      <Section
        id="members"
        eyebrow="Current members"
        title="Day-to-day channels."
        size="sm"
      >
        <div className="grid gap-x-12 gap-y-10 md:grid-cols-2">
          <Card className="flex h-full flex-col">
            <div className="flex flex-wrap items-center gap-4">
              <h3 className="font-display text-navy text-h3 font-bold">
                Discord
              </h3>
              <ChannelBadge>Fastest reply</ChannelBadge>
            </div>
            <p className="text-ink-muted text-body mt-4 leading-relaxed">
              Room changes, project team channels, ride shares to conferences,
              and the fastest way to get an answer from a chair.
            </p>
            {discord && (
              <p className="mt-auto pt-5">
                <TextLink href={discord.href} external>
                  Open the server
                </TextLink>
              </p>
            )}
          </Card>

          <Card className="flex h-full flex-col">
            <div className="flex flex-wrap items-center gap-4">
              <h3 className="font-display text-navy text-h3 font-bold">
                Mailing list
              </h3>
              <ChannelBadge>Weekly digest</ChannelBadge>
            </div>
            <p className="text-ink-muted text-body mt-4 leading-relaxed">
              A weekly digest of events, corporate info sessions, and internship
              postings. Email the chapter inbox to be added, or sign up at any
              general body meeting.
            </p>
            <p className="mt-auto pt-5">
              <TextLink href={mailingListHref} className="break-all">
                Email {site.email}
              </TextLink>
            </p>
          </Card>
        </div>
      </Section>

      <Section id="partners" size="sm">
        <CtaPanel
          eyebrow="Corporate partners"
          title="Recruit from this chapter."
          body="Info sessions, technical workshops, resume book access, and named sponsorship of a signature event. Write to the chapter inbox and the external vice president will follow up."
        >
          <Button variant="solid" href={packet.href} external={packet.external}>
            {packet.label}
          </Button>
          <Button href="/sponsors" variant="ghost">
            See the tiers
          </Button>
          <p className="text-body-sm mt-2 w-full text-white/85">
            Direct inbox:{" "}
            <a
              href={`mailto:${site.email}`}
              className="hover:text-gold-bright hover:decoration-gold-bright inline-flex min-h-11 w-auto! items-center font-semibold underline decoration-white/45 underline-offset-4 transition"
            >
              {site.email}
            </a>
          </p>
        </CtaPanel>
      </Section>
    </>
  );
}
