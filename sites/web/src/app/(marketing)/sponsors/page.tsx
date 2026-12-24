import {
  Button,
  ClosingBand,
  PageHeader,
  RuledList,
  Section,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { inlineLink, posterHeading, sheet } from "~/components/site/layout";
import { SponsorWall } from "~/components/site/sponsor-wall";
import { site } from "~/data/site";
import { getSponsors, getSponsorTiers } from "~/data/site-content";
import { packetAction } from "~/data/sponsors";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { schoolYear } from "~/lib/terms";
import { cn } from "~/lib/utils";

// The school year below rolls over on its own, without a deploy.
export const revalidate = 3600;

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Sponsors | SASE at Georgia Tech",
    description:
      "Sponsor SASE at Georgia Tech and recruit from hundreds of Georgia Tech engineering, computing, science, and business students. Tiers, perks, and how to start.",
    path: "/sponsors",
  }),
);

const reach = [
  {
    label: "Who you reach",
    body: "Undergraduates and graduate students across computing, every engineering discipline, the sciences, and Scheller business.",
  },
  {
    label: "What you get",
    body: "Info sessions, technical workshops, resume book access, and named sponsorship of a signature chapter event.",
  },
  {
    label: "When to start",
    body: "Fall recruiting slots are set over the summer. Spring slots are set in December.",
  },
];

export default async function SponsorsPage() {
  const [tiers, { sponsors, packet: savedPacket }] = await Promise.all([
    getSponsorTiers(),
    getSponsors(),
  ]);
  // react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, the school year is computed once on the server
  const year = schoolYear(new Date());
  const packet = packetAction(savedPacket);
  const hasPartners = sponsors.length > 0;

  return (
    <>
      <JsonLd data={breadcrumbSchema("Sponsors", "/sponsors")} />
      <PageHeader
        title="Sponsors."
        body="Sponsoring SASE GT puts your company in front of hundreds of Georgia Tech students in engineering, computing, and the sciences."
      />

      {tiers.length > 0 && (
        <Section id="tiers" title="Pick a level, or ask for something custom.">
          <ul role="list" className="grid gap-5 lg:grid-cols-3">
            {tiers.map((tier, i) => {
              const top = i === 0;
              return (
                <li
                  key={tier.tier}
                  className={cn(
                    sheet,
                    "@container flex flex-col p-6 lg:p-8",
                    top && "bg-navy-deep text-white",
                  )}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-2xl font-black tracking-tight uppercase">
                      {tier.tier}
                    </h3>
                    {top && (
                      <span className="bg-gold-bright text-navy-deep text-eyebrow tracking-caps rounded-full px-3 py-1 font-bold uppercase">
                        Signature
                      </span>
                    )}
                  </div>
                  <p className="font-poster mt-4 text-[clamp(3rem,20cqi,5.5rem)] leading-none">
                    {tier.amount}
                  </p>
                  <p className="text-eyebrow tracking-caps mt-6 mb-3 font-bold uppercase">
                    Includes
                  </p>
                  <RuledList
                    items={tier.perks}
                    className={cn(
                      "text-body [&>li]:font-medium",
                      top && "border-white/30 [&>li]:border-white/30",
                    )}
                  />
                  <div className="mt-auto pt-7">
                    <Button
                      href={`mailto:${site.email}?subject=${encodeURIComponent(`${tier.tier} tier sponsorship`)}`}
                      variant={top ? "solid" : "frame"}
                      className="w-full justify-center"
                    >
                      Start with {tier.tier}
                    </Button>
                  </div>
                </li>
              );
            })}
          </ul>
        </Section>
      )}

      {/* Until there are logos the page invites the first partner instead: an
          empty wall advertises that the chapter has none. */}
      {hasPartners && (
        <Section
          tone="pale"
          eyebrow={year}
          title="Our partners."
          lead="The companies that recruit with and support SASE GT this year."
        >
          <SponsorWall sponsors={sponsors} />
        </Section>
      )}

      <Section
        tone={hasPartners ? "paper" : "pale"}
        eyebrow={hasPartners ? undefined : year}
        title={
          hasPartners ? "Why partner with SASE GT." : "Partner slots are open."
        }
        lead={
          hasPartners
            ? "Early partners choose their event first."
            : "We are looking for corporate partners for the coming year."
        }
      >
        <dl className="grid gap-x-10 gap-y-8 md:grid-cols-3">
          {reach.map((item) => (
            <div
              key={item.label}
              className="border-navy-deep border-t-[3px] pt-5"
            >
              <dt className="text-xl font-black tracking-tight uppercase">
                {item.label}
              </dt>
              <dd className="text-body mt-3">{item.body}</dd>
            </div>
          ))}
        </dl>
      </Section>

      <Section size="sm">
        <div className={cn(sheet, "@container p-6 sm:p-10")}>
          <h2 className={posterHeading}>Need a custom package?</h2>
          <p className="text-body max-w-measure mt-4">
            Every tier is negotiable, and single-event sponsorships are
            available. Email the chapter and the officer who handles corporate
            relations will reply.
          </p>
          <div className="mt-6 flex flex-col items-start gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8">
            <Button
              href={packet.href}
              external={packet.external}
              className="w-full justify-center sm:w-auto"
            >
              {packet.label}
            </Button>
            <a
              href={`mailto:${site.email}`}
              className={cn(
                inlineLink,
                "text-body-sm inline-flex min-h-11 items-center break-all",
              )}
            >
              {site.email}
            </a>
          </div>
        </div>
      </Section>

      {!hasPartners && (
        <ClosingBand
          eyebrow="Open to every company"
          title="Become our first partner."
          body="Early partners choose their event first. Tell us what you are recruiting for and the officer who handles corporate relations will reply."
        >
          <Button
            href={`mailto:${site.email}?subject=${encodeURIComponent("Becoming a SASE GT partner")}`}
          >
            Email us
          </Button>
          {tiers.length > 0 && (
            <Button href="#tiers" variant="frame" className="bg-white">
              See the tiers
            </Button>
          )}
        </ClosingBand>
      )}
    </>
  );
}
