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
        title="Sponsors"
        body="Recruit from hundreds of Georgia Tech undergraduate and graduate students in computing, engineering, the sciences, and business."
      />

      {tiers.length > 0 && (
        <Section id="tiers" title="Pick a level, or ask for something custom">
          <ul role="list" className="grid gap-5 lg:grid-cols-3">
            {tiers.map((tier, i) => {
              const top = i === 0;
              return (
                <li
                  key={tier.tier}
                  className={cn(
                    sheet,
                    "@container flex flex-col p-6 wrap-anywhere lg:p-8",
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
                  {tier.perks.length > 0 && (
                    <>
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
                    </>
                  )}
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
        <Section tone="pale" eyebrow={year} title="Our partners">
          <SponsorWall sponsors={sponsors} />
        </Section>
      )}

      {/* With no partners the tiers above already leave the gap. */}
      <Section className={hasPartners ? undefined : "pt-0!"}>
        <div className={cn(sheet, "@container p-6 sm:p-10")}>
          <h2 className={posterHeading}>Need a custom package?</h2>
          <p className="text-body max-w-measure mt-4">
            Every tier is negotiable, and single-event sponsorships are
            available. Early partners choose their event first. Fall recruiting
            slots are set over the summer; spring slots in December.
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
        <ClosingBand title="Become our first partner.">
          <Button
            href={`mailto:${site.email}?subject=${encodeURIComponent("Becoming a SASE GT partner")}`}
          >
            Email us
          </Button>
        </ClosingBand>
      )}
    </>
  );
}
