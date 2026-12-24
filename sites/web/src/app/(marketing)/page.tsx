import Image from "next/image";

import { Button, TextLink } from "~/components/site";
import { ClippedDino } from "~/components/site/clipped-dino";
import {
  EventTicket,
  HomeCalendar,
  ProgramPlate,
} from "~/components/site/home-sections";
import { JsonLd } from "~/components/site/json-ld";
import { getBoard } from "~/data/board";
import { getChapterEvents } from "~/data/chapter-events";
import {
  chapterLine,
  firstMonth,
  meeting,
  missionPillars,
} from "~/data/content";
import { homePhotos, programPhotos } from "~/data/photos-home";
import { joinHref, site } from "~/data/site";
import { getLinks, getPrograms, getSponsorTiers } from "~/data/site-content";
import { monthKeyOf } from "~/lib/event-time";
import { pageMetadata } from "~/lib/seo";
import { schoolYear } from "~/lib/terms";
import { cn } from "~/lib/utils";

// The calendar band reads the live event table, so a prerendered build would
// otherwise pin this page to whatever the calendar held at deploy time.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: `${site.name} — ${site.tagline}`,
  description:
    "The Georgia Tech chapter of the Society of Asian Scientists and Engineers. SASE KIN mentorship, resume workshops, and programs are open to all majors.",
  path: "/",
});

/** In `missionPillars` order. */
const missionFrames = [
  {
    photo: homePhotos.conventionDelegation,
    frame: "",
    position: "50% 50%",
  },
  {
    photo: homePhotos.hawksNight,
    frame: "lg:mt-14",
    position: "42% 50%",
  },
  {
    photo: homePhotos.chinatownTrip,
    frame: "lg:mt-28",
    position: "50% 78%",
  },
] as const;

const third =
  "(min-width: 1280px) 374px, (min-width: 1024px) 33vw, (min-width: 640px) 50vw, 100vw";
const half = "(min-width: 1280px) 568px, (min-width: 640px) 50vw, 100vw";

/** In the programs' order: an uneven grid, the first card twice the height. */
const plates = [
  {
    cell: "sm:col-span-2 lg:col-span-3 lg:row-span-2",
    sizes: "(min-width: 1280px) 568px, (min-width: 1024px) 50vw, 100vw",
    title: "text-[clamp(1.375rem,11.5cqi,3.75rem)]",
  },
  {
    cell: "lg:col-span-3",
    sizes: half,
    title: "text-[clamp(1.375rem,11.5cqi,3.5rem)]",
  },
  {
    cell: "lg:col-span-3",
    sizes: half,
    title: "text-[clamp(1.375rem,11.5cqi,2.625rem)]",
  },
  {
    cell: "lg:col-span-2",
    sizes: third,
    title: "text-[clamp(1.375rem,11.5cqi,2.625rem)]",
  },
  {
    cell: "lg:col-span-2",
    sizes: third,
    title: "text-[clamp(1.375rem,11.5cqi,2.625rem)]",
  },
  {
    cell: "sm:col-span-2 lg:col-span-2",
    sizes: "(min-width: 1280px) 374px, (min-width: 1024px) 33vw, 100vw",
    title: "text-[clamp(1.375rem,11.5cqi,2.625rem)]",
  },
] as const;

/** What to say, and where to send people, when there is little on the calendar. */
function MoreDates({
  message,
  links: { instagram, discord },
}: {
  message: string;
  links: Awaited<ReturnType<typeof getLinks>>;
}) {
  return (
    <>
      <p className="text-body">{message}</p>
      <div className="mt-2 flex flex-wrap gap-x-8">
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
    </>
  );
}

export default async function Home() {
  const [{ upcoming, past }, board, links, programs, tiers] = await Promise.all(
    [
      getChapterEvents(),
      getBoard(),
      getLinks(),
      getPrograms(),
      getSponsorTiers(),
    ],
  );
  const { discord } = links;
  const hosted = upcoming.filter((event) => !event.reminder);
  const nextUp = hosted[0];
  const tickets = hosted.slice(0, 4);
  // An event stays listed for a day after it starts, so the month follows the
  // first one still to come.
  // react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, read once on the server
  const now = new Date();
  const monthEvent = hosted.find((event) => event.startsAt > now) ?? nextUp;
  // The month beside the tickets counts the events already held in it.
  const calendar = [...past.filter((event) => !event.reminder), ...hosted];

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

      <section className="bg-gold-bright dino-host pb-14 lg:px-6 lg:pt-2 lg:pb-20">
        {/* The photo and the card share one grid cell, so they overlap without
            either being positioned out of the flow. */}
        <div className="max-w-content mx-auto grid">
          <div className="relative aspect-[5/4] overflow-hidden sm:aspect-[16/10] lg:col-start-1 lg:row-start-1 lg:ml-80 lg:aspect-auto lg:h-[32rem] lg:rounded-[1.125rem] xl:ml-[25rem] xl:h-[36rem]">
            <Image
              src={homePhotos.seattleDelegation.src}
              alt={homePhotos.seattleDelegation.alt}
              fill
              priority
              fetchPriority="high"
              sizes="(min-width: 1280px) 768px, (min-width: 1024px) 70vw, 100vw"
              placeholder="blur"
              className="object-cover object-[25%_60%] lg:object-[0%_60%]"
            />
          </div>

          <div className="relative z-10 mx-4 -mt-8 self-start sm:mx-6 sm:-mt-12 lg:col-start-1 lg:row-start-1 lg:mx-0 lg:mt-44 lg:w-[29rem] xl:w-[35rem]">
            <div className="home-card-in @container relative rounded-[1.125rem] bg-white p-5 pt-9 shadow-[8px_8px_0_var(--navy-deep)] sm:p-8 sm:pt-12 lg:p-9 lg:pt-14 lg:shadow-[12px_12px_0_var(--navy-deep)] xl:p-10 xl:pt-16">
              <ClippedDino className="right-2 h-24 sm:right-4 sm:h-36 lg:right-auto lg:left-10 lg:h-44" />
              <h1 className="font-poster text-navy-deep text-[clamp(2.5rem,17cqi,5.75rem)] leading-[0.9]">
                <span className="block">Find your</span>{" "}
                <span className="block">people in</span>{" "}
                <span className="block">STEM.</span>
              </h1>
              <p className="text-body mt-4 sm:mt-6">
                We are the Georgia Tech chapter of the Society of Asian
                Scientists and Engineers. We run SASE KIN mentorship, recruiter
                workshops, and semester-long project teams. Every Georgia Tech
                student can join.
              </p>
              <div className="mt-5 flex flex-col gap-3 sm:mt-7 sm:flex-row sm:flex-wrap">
                <Button
                  href={joinHref}
                  className="dino-trigger w-full justify-center sm:w-auto"
                >
                  Become a member
                </Button>
                <Button
                  href="/events"
                  variant="frame"
                  className="w-full justify-center sm:w-auto"
                >
                  See every event
                </Button>
              </div>
            </div>
          </div>
        </div>
      </section>

      <section className="bg-dino-pale text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content mx-auto">
          <div className="grid gap-6 lg:grid-cols-[7fr_4fr] lg:items-end lg:gap-14">
            <div className="@container">
              <h2 className="font-poster text-[clamp(2.75rem,16cqi,7rem)] leading-[0.86]">
                Upcoming events
              </h2>
            </div>
            <div>
              <h3 className="text-xl font-extrabold">When we meet</h3>
              <p className="text-body mt-1">{meeting.summary}</p>
            </div>
          </div>

          {monthEvent ? (
            <div className="home-events mt-10 grid gap-8 lg:mt-14 lg:grid-cols-[23.75rem_1fr] lg:items-start">
              <div className="lg:col-start-2 lg:row-start-1">
                <ul role="list" className="grid gap-4">
                  {tickets.map((event, i) => (
                    <li key={event.id}>
                      <EventTicket event={event} slot={i + 1} />
                    </li>
                  ))}
                </ul>
                {hosted.length === 1 && (
                  <div className="mt-6">
                    <MoreDates
                      message="Nothing else is scheduled yet. New dates go on Instagram first."
                      links={links}
                    />
                  </div>
                )}
              </div>
              <div className="w-full max-w-[26rem] lg:col-start-1 lg:row-start-1">
                <HomeCalendar
                  month={monthKeyOf(monthEvent.startsAt)}
                  events={calendar}
                  tickets={tickets}
                />
              </div>
            </div>
          ) : (
            <div className="border-navy-deep mt-10 rounded-[1.125rem] border-2 bg-white p-6 sm:p-8">
              <MoreDates
                message="No events are scheduled right now. New dates go on Instagram first."
                links={links}
              />
            </div>
          )}

          {hosted.length > 1 && (
            <Button
              href="/events"
              className="mt-9 w-full justify-center text-center max-sm:has-[>svg]:px-3 sm:w-auto"
            >
              Every event, past and upcoming
            </Button>
          )}
        </div>
      </section>

      <section className="bg-gold-bright text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content @container mx-auto">
          <h2 className="font-poster text-[clamp(3.5rem,20cqi,4.5rem)] leading-[0.86] sm:text-[clamp(4.5rem,13.5cqi,9.5rem)]">
            Our mission
          </h2>
          <p className="text-lead mt-5">
            The three parts of SASE&apos;s national mission.
          </p>

          <ul
            role="list"
            className="mt-10 grid gap-y-12 md:grid-cols-3 md:gap-x-5"
          >
            {missionPillars.map((pillar, i) => {
              const { photo, frame, position } = missionFrames[i]!;
              return (
                <li
                  key={pillar.title}
                  className={cn("settle @container", frame)}
                >
                  <div
                    className={cn(
                      "bg-navy-deep relative aspect-[4/3] overflow-hidden rounded-[1.125rem]",
                      i > 0 && "lg:aspect-[9/10]",
                    )}
                  >
                    <Image
                      src={photo.src}
                      alt={photo.alt}
                      fill
                      sizes="(min-width: 1280px) 370px, (min-width: 768px) 33vw, 100vw"
                      placeholder="blur"
                      className="object-cover"
                      style={{ objectPosition: position }}
                    />
                  </div>
                  <h3 className="font-poster mt-6 text-[clamp(1.75rem,13cqi,3.125rem)] leading-none">
                    {pillar.title}
                  </h3>
                  <p className="text-body mt-3">{pillar.body}</p>
                </li>
              );
            })}
          </ul>

          <p className="mt-14 text-[clamp(1.5rem,3.4cqi,2.125rem)] leading-tight font-extrabold tracking-tight text-balance">
            {chapterLine}
          </p>
          <TextLink
            href="/about"
            className="text-navy-deep hover:text-navy-deep mt-3"
          >
            More about the chapter
          </TextLink>
        </div>
      </section>

      <section className="bg-paper text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content @container mx-auto">
          <h2 className="font-poster text-[clamp(2.75rem,15.5cqi,4rem)] leading-[0.86] sm:text-[clamp(4rem,11cqi,7rem)]">
            Our programs
          </h2>
          <ul
            role="list"
            className="mt-10 grid gap-5 sm:grid-cols-2 lg:mt-12 lg:grid-cols-6 lg:grid-rows-[minmax(19rem,auto)_minmax(19rem,auto)_minmax(23rem,auto)]"
          >
            {programs.map((program, i) => (
              <li key={program.slug} className={cn("settle", plates[i]!.cell)}>
                <ProgramPlate
                  href={`/programs#${program.slug}`}
                  title={program.title}
                  body={program.body}
                  photo={programPhotos[program.slug]}
                  sizes={plates[i]!.sizes}
                  titleClassName={plates[i]!.title}
                  photoClassName={
                    i === 0 ? "sm:min-h-80 lg:min-h-48" : undefined
                  }
                />
              </li>
            ))}
          </ul>
          <TextLink href="/programs" className="mt-6">
            Read about each program
          </TextLink>
        </div>
      </section>

      {/* The hesitation to answer is not "what is SASE" but "what happens if I
          show up alone". */}
      <section className="bg-dino-pale text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content mx-auto grid gap-12 lg:grid-cols-2 lg:gap-14">
          <div className="@container">
            <h2 className="font-poster text-[clamp(2.75rem,15.5cqi,7rem)] leading-[0.86] lg:text-[clamp(4rem,20cqi,7rem)]">
              Your first month
            </h2>
            <p className="text-lead mt-6">
              You do not need a technical major or any experience.
            </p>
            <div className="relative mt-9 aspect-[556/560] max-w-[34.75rem]">
              <div className="settle border-navy-deep absolute top-0 left-0 aspect-[47/33] w-[84%] overflow-hidden rounded-[1.125rem] border-[6px]">
                <Image
                  src={homePhotos.campusTabling.src}
                  alt={homePhotos.campusTabling.alt}
                  fill
                  sizes="(min-width: 640px) 470px, 80vw"
                  placeholder="blur"
                  className="object-cover"
                />
              </div>
              <div className="settle border-navy-deep absolute right-0 bottom-0 aspect-[43/30] w-[77%] overflow-hidden rounded-[1.125rem] border-[6px]">
                <Image
                  src={homePhotos.generalBody.src}
                  alt={homePhotos.generalBody.alt}
                  fill
                  sizes="(min-width: 640px) 430px, 75vw"
                  placeholder="blur"
                  className="object-cover"
                />
              </div>
            </div>
          </div>

          <div>
            <ol role="list">
              {firstMonth.map((step) => (
                <li
                  key={step.when}
                  className="settle border-navy-deep grid gap-2 border-b-[3px] py-7 first:pt-0 sm:grid-cols-[6.5rem_1fr] sm:gap-5"
                >
                  <span className="text-gold-ink pt-1.5 font-mono text-sm">
                    {step.when}
                  </span>
                  <div>
                    <h3 className="text-[clamp(1.5rem,2.6vw,2rem)] leading-[1.05] font-black tracking-tight">
                      {step.title}
                    </h3>
                    <p className="text-body mt-2">{step.body}</p>
                  </div>
                </li>
              ))}
            </ol>
            <Button
              href={joinHref}
              className="mt-9 w-full justify-center sm:w-auto"
            >
              Join SASE
            </Button>
          </div>
        </div>
      </section>

      <section className="bg-paper text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content mx-auto grid items-start gap-14 lg:grid-cols-[5fr_7fr] lg:gap-12">
          <div className="@container">
            <h2 className="font-poster text-[clamp(3rem,15.5cqi,5.75rem)] leading-[0.86] lg:text-[clamp(3rem,20cqi,5.75rem)]">
              The board
            </h2>
            <p className="text-lead mt-5">
              Members elect the board each spring.
            </p>
            <ul role="list" className="mt-6">
              {board.slice(0, 4).map((member) => (
                <li
                  key={member.name ?? member.role}
                  className="border-navy-deep border-t-[3px] py-4"
                >
                  <h3 className="text-2xl leading-tight font-black tracking-tight">
                    {member.role}
                  </h3>
                  <p className="text-body mt-1">{member.name ?? "Seat open"}</p>
                </li>
              ))}
            </ul>
            <Button
              href="/board"
              variant="frame"
              className="mt-4 w-full justify-center sm:w-auto"
            >
              See the full board
            </Button>
          </div>

          {/* Partners. An invitation, not a wall of empty logo tiles. */}
          <div className="bg-navy-deep @container rounded-[1.125rem] p-6 text-white sm:p-11">
            <h2 className="font-poster text-[clamp(1.75rem,12cqi,4.5rem)] leading-[0.9]">
              Recruit from this chapter
            </h2>
            <h3 className="mt-6 text-[clamp(1.375rem,5cqi,1.875rem)] leading-tight font-extrabold tracking-tight">
              Partner slots are open for{" "}
              {/* react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, the school year is computed once on the server */}
              {schoolYear(new Date()).replace("-", "–")}.
            </h3>
            <p className="text-body mt-3">
              Sponsors can hold an info session, run a workshop, or put their
              name on a signature event. Every tier includes the member resume
              book.
            </p>
            <ul role="list" className="border-gold-bright mt-6 border-t-2">
              {[
                "Info sessions and technical workshops",
                "Resume book access",
                "Named signature events",
                "Logo on chapter apparel",
              ].map((perk) => (
                <li
                  key={perk}
                  className="border-gold-bright text-lead border-b-2 py-3.5 font-bold"
                >
                  {perk}
                </li>
              ))}
            </ul>
            <Button
              href="/sponsors"
              variant="solid"
              className="mt-8 w-full justify-center sm:w-auto"
            >
              {tiers.length > 0
                ? "See sponsorship tiers"
                : "Sponsor the chapter"}
            </Button>
          </div>
        </div>
      </section>

      {/* Runs to the footer: the negative margin cancels the footer's own top
          margin, and the bottom padding keeps its dino clear of the text. */}
      <section className="bg-gold-bright text-navy-deep -mb-20 px-5 pt-14 pb-24 sm:-mb-24 sm:px-6 sm:pb-28">
        <div className="max-w-content @container mx-auto">
          <div className="border-navy-deep flex flex-col gap-8 border-t-[6px] pt-10 lg:flex-row lg:items-end lg:justify-between">
            <div>
              <h2 className="max-w-[30rem] text-[clamp(2rem,4cqi,2.5rem)] leading-[1.05] font-black tracking-tight text-balance">
                Open to every major and every year.
              </h2>
              <p className="text-lead mt-3">
                Come to a general body meeting. Membership is free.
              </p>
            </div>
            <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap">
              <Button
                href={joinHref}
                className="w-full justify-center sm:w-auto"
              >
                Join SASE GT
              </Button>
              <Button
                href="/contact"
                variant="frame"
                className="w-full justify-center bg-white sm:w-auto"
              >
                Contact us
              </Button>
              {discord && (
                <Button
                  href={discord.href}
                  variant="frame"
                  external
                  className="w-full justify-center bg-white sm:w-auto"
                >
                  Join the {discord.label}
                </Button>
              )}
            </div>
          </div>
          <p
            aria-hidden="true"
            className="font-poster mt-14 text-[22.5cqi] leading-[0.8] whitespace-nowrap select-none"
          >
            SASE GT
          </p>
        </div>
      </section>
    </>
  );
}
