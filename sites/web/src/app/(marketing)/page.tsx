import { ArrowRight } from "lucide-react";
import Image from "next/image";
import Link from "next/link";

import { eventPagePath } from "~/app/portal/_lib/paths";
import {
  BoardRow,
  Button,
  Card,
  Eyebrow,
  EventCard,
  Icon,
  Marquee,
  PhotoMosaic,
  PillarGrid,
  SaseDino,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { LanyardBadge } from "~/components/site/lanyard-badge";
import { Badge } from "~/components/ui/badge";
import {
  Card as UiCard,
  CardContent,
  CardDescription,
} from "~/components/ui/card";
import { getBoard } from "~/data/board";
import { getChapterEvents } from "~/data/chapter-events";
import {
  firstMonth,
  marqueeItems,
  meeting,
  missionPillars,
  programs,
  chapterLine,
} from "~/data/content";
import { galleryPhotos, homePhotos } from "~/data/photos-home";
import { discord, instagram, joinHref, site } from "~/data/site";
import { cn } from "~/lib/utils";
import { pageMetadata } from "~/lib/seo";
import { schoolYear } from "~/lib/terms";

// The hero and calendar band read the live event table, so a prerendered build
// would otherwise pin this page to whatever the calendar held at deploy time.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: `${site.name} — ${site.tagline}`,
  description:
    "The Georgia Tech chapter of the Society of Asian Scientists and Engineers. SASE KIN mentorship, resume workshops, and programs are open to all majors.",
  path: "/",
});

export default async function Home() {
  const [{ upcoming }, board] = await Promise.all([
    getChapterEvents(),
    getBoard(),
  ]);
  const hosted = upcoming.filter((event) => !event.reminder);
  const nextUp = hosted[0];
  // The hero already prints the soonest event, so the band starts after it.
  const calendar = hosted.slice(1, 4);

  return (
    <>
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "WebSite",
          "@id": `${site.url}/#website`,
          url: site.url,
          name: site.name,
          alternateName: site.shortName,
          description: site.description,
          publisher: { "@id": `${site.url}/#organization` },
          inLanguage: "en-US",
        }}
      />

      <section className="px-5 sm:px-6">
        <div className="max-w-content dino-hop-host mx-auto grid items-start gap-x-16 gap-y-12 pt-8 pb-12 lg:grid-cols-[1.15fr_0.85fr] lg:pt-14 lg:pb-16">
          <div>
            <h1 className="font-display text-navy text-hero font-bold text-balance">
              Find your people in STEM.
            </h1>
            <p className="text-lead text-ink-muted max-w-measure mt-6 sm:mt-8">
              We are the Georgia Tech chapter of the Society of Asian Scientists
              and Engineers. SASE KIN, recruiter workshops, and semester-long
              build teams, open to every student on campus, any major, any
              background.
            </p>
            <div className="mt-8 flex flex-col items-stretch gap-4 sm:mt-10 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8 sm:gap-y-5">
              <Button
                href={joinHref}
                className="dino-trigger w-full justify-center sm:w-auto"
              >
                Become a member
              </Button>
              <Button
                href="/events"
                variant="outline"
                className="dino-trigger w-full justify-center sm:w-auto"
              >
                See every event
              </Button>
            </div>
            <div className="border-hairline max-w-measure mt-10 border-t pt-5">
              <Eyebrow tone="gold">When we meet</Eyebrow>
              <p className="text-ink-muted text-body-sm mt-3">
                {meeting.summary}
              </p>
            </div>
          </div>

          <LanyardBadge
            photo={homePhotos.conventionDelegation}
            // react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, the school year is computed once on the server
            year={schoolYear(new Date()).replace(
              /^(\d{4})-\d{2}(\d{2})$/,
              "$1–$2",
            )}
            next={
              nextUp
                ? {
                    title: nextUp.title,
                    when: nextUp.displayDate,
                    where: nextUp.location,
                    href: eventPagePath(nextUp.id),
                  }
                : null
            }
          />
        </div>
      </section>

      <Marquee items={marqueeItems} />

      {/* The photograph is decorative, so it takes an empty alt and sits behind
          a scrim that holds the gold at AA for large text. Opacity and scrim
          leave about 4% of it showing, so `sizes` asks a phone for a fraction
          of the slot: 25vw picks the 384w candidate on a 2x to 3x phone, not
          the 1200w one that 100vw picks at 412px and 2.6x. */}
      <section className="bg-navy relative overflow-hidden px-5 py-14 sm:px-6 sm:py-24">
        <Image
          src={homePhotos.generalBody.src}
          alt=""
          fill
          sizes="(min-width: 1024px) 100vw, 25vw"
          placeholder="blur"
          className="object-cover object-center opacity-25"
        />
        <div className="bg-navy/85 absolute inset-0" />
        <p className="max-w-content font-display text-gold-bright text-h1 relative mx-auto border-t-2 border-white/70 pt-10 font-bold tracking-tight text-balance sm:pt-14">
          {chapterLine}
        </p>
      </section>

      <Section
        title="Three commitments we hold each other to."
        lead="SASE's national mission, run at chapter scale on the Flats."
      >
        <PillarGrid pillars={missionPillars} />
        <div className="mt-8">
          <TextLink href="/about">More about the chapter</TextLink>
        </div>
      </Section>

      <Section title="What membership actually gets you.">
        <ul role="list" className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
          {programs.map((program) => (
            <li key={program.slug} className="h-full">
              <UiCard className="group border-hairline hover:border-gold hover:bg-cream has-[a:focus-visible]:ring-ring/50 relative h-full gap-0 rounded-xl bg-transparent py-7 shadow-none transition duration-200 has-[a:focus-visible]:ring-[3px]">
                <div className="px-6">
                  <span className="bg-cream flex size-12 items-center justify-center rounded-lg">
                    <Icon
                      name={program.icon}
                      className="text-gold-ink size-6 shrink-0"
                    />
                  </span>
                  <h3 className="font-display text-navy text-h3 mt-5 font-bold">
                    <Link
                      href={`/programs#${program.slug}`}
                      className="outline-none after:absolute after:inset-0 after:rounded-xl"
                    >
                      {program.title}
                    </Link>
                  </h3>
                </div>
                <CardContent>
                  <CardDescription className="text-ink-muted text-body mt-3">
                    {program.body}
                  </CardDescription>
                  <span
                    aria-hidden="true"
                    className="text-navy text-body-sm mt-5 flex items-center gap-2 font-semibold"
                  >
                    Details
                    <ArrowRight className="size-4 shrink-0 transition-transform duration-300 group-hover:translate-x-1" />
                  </span>
                </CardContent>
              </UiCard>
            </li>
          ))}
        </ul>
        <div className="mt-8">
          <TextLink href="/programs">Read about each program</TextLink>
        </div>
      </Section>

      {/* The hesitation to answer is not "what is SASE" but "what happens if I
          show up alone". */}
      <Section
        title="What happens if you just show up."
        lead="You do not need a friend already in it, a technical major, or a plan."
        tone="dino"
      >
        <ol
          role="list"
          className="grid gap-x-10 gap-y-12 sm:grid-cols-2 lg:grid-cols-4"
        >
          {firstMonth.map((step, i) => (
            <li key={step.when} className="border-gold border-t-2 pt-6">
              <div className="flex items-center gap-4">
                <span
                  aria-hidden="true"
                  className="font-display text-gold-ink text-numeral font-bold"
                >
                  0{i + 1}
                </span>
                <Badge
                  variant="secondary"
                  className="text-eyebrow tracking-masthead rounded-md bg-white font-semibold uppercase"
                >
                  {step.when}
                </Badge>
              </div>
              <h3 className="font-display text-navy text-h3 mt-5 font-bold">
                {step.title}
              </h3>
              <p className="text-ink-muted text-body-sm mt-3">{step.body}</p>
            </li>
          ))}
        </ol>
        <div className="mt-12 flex flex-col gap-6 sm:flex-row sm:items-end sm:justify-between">
          <Button href={joinHref} className="w-full justify-center sm:w-auto">
            Join SASE
          </Button>
          <SaseDino className="-mb-12 h-28 self-end sm:-mb-20 sm:h-36 lg:-mb-28" />
        </div>
      </Section>

      <Section
        title="A year of it, roughly."
        lead="Convention delegations, campus tabling, service nights, Hawks games, and the trips in between."
        tone="paper"
      >
        <PhotoMosaic photos={galleryPhotos} />
      </Section>

      <Section
        layout="split"
        title="The people running the chapter."
        lead="Every seat is elected by the membership each spring."
      >
        <ul role="list" className="border-hairline border-t">
          {board.slice(0, 4).map((member) => (
            <BoardRow key={member.name ?? member.role} member={member} />
          ))}
        </ul>
        <div className="mt-6">
          <TextLink href="/board">See the full board</TextLink>
        </div>
      </Section>

      <Section title="What's coming up.">
        {calendar.length > 0 ? (
          <>
            <ul
              role="list"
              className={cn(
                "grid gap-x-10 gap-y-10 md:grid-cols-2",
                calendar.length > 2 && "lg:grid-cols-3",
              )}
            >
              {calendar.map((event) => (
                <li key={event.id}>
                  <EventCard event={event}>
                    <TextLink href={eventPagePath(event.id)}>
                      Event details
                    </TextLink>
                  </EventCard>
                </li>
              ))}
            </ul>
            <div className="mt-8">
              <TextLink href="/events">Every event, past and upcoming</TextLink>
            </div>
          </>
        ) : (
          <Card>
            <p className="text-ink-muted text-body">
              {nextUp
                ? "Nothing else is on the books past the meeting above yet. Instagram gets new dates first."
                : "No dates are posted right now. Instagram gets new ones first."}
            </p>
            <div className="mt-3 flex flex-wrap gap-x-8">
              {instagram && (
                <TextLink href={instagram.href} external>
                  Follow on {instagram.label}
                </TextLink>
              )}
              {discord && (
                <TextLink href={discord.href} external>
                  Join the {discord.label}
                </TextLink>
              )}
              <TextLink href="/events#past">Past events</TextLink>
            </div>
          </Card>
        )}
      </Section>

      {/* Partners. An invitation, not a wall of empty logo tiles. */}
      <Section title="Recruit from this chapter.">
        <Card tone="navy">
          <div className="grid gap-10 lg:grid-cols-[1.2fr_0.8fr] lg:items-center">
            <div>
              <h3 className="font-display text-h2 font-bold text-balance text-white">
                Partner slots are open for{" "}
                {/* react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, the school year is computed once on the server */}
                {schoolYear(new Date()).replace("-", "–")}.
              </h3>
              <p className="mt-5 text-white/75">
                Sponsorship runs from a single info session to a named signature
                event. Every tier includes access to the member resume book and
                a direct line to Georgia Tech engineers, scientists, and
                business students.
              </p>
              <div className="mt-8">
                <Button
                  href="/sponsors"
                  variant="solid"
                  className="w-full justify-center sm:w-auto"
                >
                  See sponsorship tiers
                </Button>
              </div>
            </div>
            <ul role="list" className="space-y-4">
              {[
                "Info sessions and technical workshops",
                "Resume book access",
                "Named signature events",
                "Logo on chapter apparel",
              ].map((perk) => (
                <li
                  key={perk}
                  className="flex items-start gap-3 border-b border-white/10 pb-4 text-white/85"
                >
                  <span
                    aria-hidden="true"
                    className="hex-face bg-gold-bright mt-2 size-2 shrink-0"
                  />
                  {perk}
                </li>
              ))}
            </ul>
          </div>
        </Card>
      </Section>

      {/* Deliberately outside the numbered sequence: the last thing on the page
          is the invitation, not another section. */}
      <section className="px-5 pt-8 pb-10 sm:px-6 sm:pt-10 sm:pb-16 lg:pt-12 lg:pb-20">
        <div className="max-w-content mx-auto">
          <div className="rule-heavy grid gap-x-16 gap-y-6 pt-10 lg:grid-cols-[1.35fr_1fr] lg:items-end">
            <h2 className="font-display text-navy text-h1 font-bold tracking-tight text-balance">
              Every major. Every year. Everyone welcome.
            </h2>
            <p className="text-ink-muted text-lead max-w-measure lg:pb-2">
              Show up to one general body meeting. Membership is free, and you
              will know by the end of it whether this is your crowd.
            </p>
          </div>
          <div className="mt-10 flex flex-col items-stretch gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8 sm:gap-y-5">
            <Button href={joinHref} className="w-full justify-center sm:w-auto">
              Join SASE GT
            </Button>
            <Button
              href="/contact"
              variant="outline"
              className="w-full justify-center sm:w-auto"
            >
              Ask us anything
            </Button>
            {discord && (
              <Button
                href={discord.href}
                variant="outline"
                external
                className="w-full justify-center sm:w-auto"
              >
                Join the {discord.label}
              </Button>
            )}
          </div>
        </div>
      </section>
    </>
  );
}
