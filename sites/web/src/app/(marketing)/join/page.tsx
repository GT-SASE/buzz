import Link from "next/link";

import {
  Button,
  ClosingBand,
  FactList,
  PageHeader,
  RuledList,
  Section,
} from "~/components/site";
import { ClippedDino } from "~/components/site/clipped-dino";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import {
  inlineLink,
  mainSheet,
  posterHeading,
  sheet,
} from "~/components/site/layout";
import { RecruitingGate } from "~/components/site/recruiting-gate";
import { meeting } from "~/data/content";
import { getCommitteeRecruiting, listNames } from "~/data/committee-recruiting";
import { committeeExpectations } from "~/data/committees";
import { joinHref, site } from "~/data/site";
import { getFaqs, getLinks } from "~/data/site-content";
import { breadcrumbSchema, faqSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Join SASE at Georgia Tech",
    description:
      "How to join SASE at Georgia Tech in three steps. Membership is free: no application, no dues, and no major requirement.",
    path: "/join",
  }),
);

type StepLink = { label: string; href: string; external?: boolean };

type Step = { title: string; body: string; links: StepLink[] };

const stepsWith = (feeds: { label: string; href: string }[]): Step[] => [
  {
    title: "Come to a general body meeting",
    body: `No membership required to show up. ${meeting.summary}`,
    links: [{ label: "See the calendar", href: "/events" }],
  },
  {
    title: "Check in at the door",
    body: "Scan the QR code on the presentation screen with the member portal. You earn that event's points.",
    links: [{ label: "Open the member portal", href: "/portal/start" }],
  },
  {
    title: "Follow the chapter feeds",
    body: "Room changes, corporate info sessions, and internship postings go out on our feeds first.",
    links: feeds.map((social) => ({
      label: social.label,
      href: social.href,
      external: true,
    })),
  },
];

const meetingRows = [
  { term: "Cadence", detail: meeting.cadence },
  { term: "Day", detail: meeting.day },
  { term: "Time", detail: meeting.time },
  { term: "Where", detail: meeting.location },
];

const stepLink = cn(inlineLink, "inline-flex min-h-11 items-center");

const cardTitle = "text-2xl leading-tight font-black tracking-tight";

function StepLinks({ links }: { links: StepLink[] }) {
  if (links.length === 0) return null;
  return (
    <p className="text-body-sm mt-auto flex flex-wrap gap-x-6 gap-y-1 pt-5">
      {links.map((link) =>
        link.external ? (
          <a
            key={link.href}
            href={link.href}
            target="_blank"
            rel="noopener noreferrer"
            className={stepLink}
          >
            {link.label}
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        ) : (
          <Link key={link.href} href={link.href} className={stepLink}>
            {link.label}
          </Link>
        ),
      )}
    </p>
  );
}

export const revalidate = 3600;

export default async function JoinPage() {
  const [recruiting, allFaqs, links] = await Promise.all([
    getCommitteeRecruiting(),
    getFaqs(),
    getLinks(),
  ]);
  const faqs = allFaqs.filter((faq) => faq.onJoin);
  const { socials, instagram, discord, engage } = links;
  const steps = stepsWith(
    [instagram, discord, engage].filter((social) => social !== undefined),
  );

  return (
    <>
      <JsonLd data={breadcrumbSchema("Join", "/join")} />
      {faqs.length > 0 && <JsonLd data={faqSchema(faqs)} />}
      <PageHeader
        title="Join SASE GT."
        body="Open to every Georgia Tech student: any major, any year, any background."
        // Room for the dino, clipped to the card below.
        className="pb-44 lg:pb-60"
      >
        <section aria-labelledby="join-hero-heading" className="dino-host">
          <div
            className={cn(
              mainSheet,
              "home-card-in relative grid gap-6 p-6 pt-10 sm:p-9 lg:grid-cols-[minmax(0,1fr)_auto] lg:items-end lg:gap-12",
            )}
          >
            <ClippedDino className="right-3 h-28 sm:right-10 lg:h-36" />
            <div className="@container">
              <h2 id="join-hero-heading" className={posterHeading}>
                Membership is free.
              </h2>
              <p className="text-lead mt-4 max-w-md">
                There are no dues and no application. Sign in to the member
                portal, then come to a general body meeting.
              </p>
            </div>
            <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap">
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
                Find the next meeting
              </Button>
            </div>
          </div>
        </section>
      </PageHeader>

      <Section title="How to join.">
        <ol role="list" className="grid gap-5 md:grid-cols-3">
          {steps.map((step, i) => (
            <li
              key={step.title}
              className={cn(sheet, "settle flex flex-col p-6 lg:p-8")}
            >
              <span
                aria-hidden="true"
                className="font-poster text-[7rem] leading-[0.8] tabular-nums"
              >
                {i + 1}
              </span>
              <h3 className={cn(cardTitle, "mt-7")}>{step.title}</h3>
              <p className="text-body mt-3">{step.body}</p>
              <StepLinks links={step.links} />
            </li>
          ))}
        </ol>
      </Section>

      {recruiting?.open && (
        <RecruitingGate closesAt={recruiting.closesAt.getTime()}>
          <Section
            tone="pale"
            title="Want to help run the chapter?"
            lead={`${listNames(recruiting.names)} ${recruiting.names.length === 1 ? "is" : "are"} recruiting for ${recruiting.label}. Membership is still free and does not need this form. Applications close ${recruiting.closesLabel}.`}
          >
            <div className="grid gap-x-14 gap-y-10 md:grid-cols-2">
              {recruiting.committees.map((committee) => (
                <div
                  key={committee.id}
                  className="border-navy-deep flex flex-col border-t-[3px] pt-5"
                >
                  <h3 className={cardTitle}>{committee.title}</h3>
                  <p className="text-body mt-3 mb-5">{committee.blurb}</p>
                  <RuledList
                    items={committee.responsibilities}
                    className="text-body-sm mt-auto"
                  />
                </div>
              ))}
            </div>
            <div className={cn(sheet, "mt-10 p-6 sm:p-8")}>
              <h3 className={cardTitle}>What committee members can expect</h3>
              <RuledList
                items={committeeExpectations}
                className="text-body-sm mt-5 sm:grid sm:grid-cols-2 sm:gap-x-8"
              />
              <div className="mt-6 flex flex-col items-start gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
                <p className="text-body font-bold">
                  Applications close {recruiting.closesLabel}.
                </p>
                <Button
                  href="/portal/committees"
                  className="w-full justify-center sm:w-auto"
                >
                  Apply in the portal
                </Button>
              </div>
            </div>
          </Section>
        </RecruitingGate>
      )}

      <Section
        title="Time and cost."
        lead="General body meetings are the only regular commitment. Everything else is optional."
        layout="split"
      >
        <div className="grid gap-x-10 gap-y-12 md:grid-cols-2">
          <div>
            <h3 className={cn(cardTitle, "mb-4")}>General body meetings</h3>
            <FactList facts={meetingRows} />
          </div>

          <div>
            <h3 className={cn(cardTitle, "mb-4")}>Dues</h3>
            <div className="border-navy-deep border-t-2 pt-5">
              <p className="font-poster text-[5.5rem] leading-[0.85]">None</p>
              <p className="text-body mt-4">
                Membership is free, with no application and no major
                requirement. You earn points by checking in at events.
              </p>
              <p className="mt-3">
                <Link href="/programs" className={cn(stepLink, "text-body-sm")}>
                  See the programs
                </Link>
              </p>
            </div>
          </div>
        </div>
      </Section>

      {faqs.length > 0 && (
        <Section
          tone="pale"
          title="Common questions."
          lead="If yours is not here, email the chapter."
          layout="split"
        >
          {faqs.map((faq) => (
            <Disclosure key={faq.id} name="faq" summary={faq.q}>
              {faq.a}
            </Disclosure>
          ))}
          <p className="mt-6">
            <Link href="/faq" className={cn(stepLink, "text-body-sm")}>
              More questions and answers
            </Link>
          </p>
        </Section>
      )}

      <ClosingBand title="Where to find us." stacked>
        {socials.map((social) => (
          <Button
            key={social.label}
            href={social.href}
            variant="frame"
            external
            className="bg-white"
          >
            {social.label}
          </Button>
        ))}
        <Button href={`mailto:${site.email}`}>Email us</Button>
      </ClosingBand>
    </>
  );
}
