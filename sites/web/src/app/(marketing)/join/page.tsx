import Link from "next/link";

import { Button, Card, PageHeader, SaseDino, Section } from "~/components/site";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import { RecruitingGate } from "~/components/site/recruiting-gate";
import { Badge } from "~/components/ui/badge";
import { meeting } from "~/data/content";
import { getCommitteeRecruiting, listNames } from "~/data/committee-recruiting";
import { committeeExpectations } from "~/data/committees";
import { faqsById } from "~/data/faq";
import { discord, engage, instagram, joinHref, site } from "~/data/site";
import { breadcrumbSchema, faqSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Join SASE at Georgia Tech",
    description:
      "How to join SASE at Georgia Tech in three steps. Membership is free: no application, no dues, and no major requirement.",
    path: "/join",
  }),
);

type StepLink = { label: string; href: string; external?: boolean };

const steps: { title: string; body: string; links: StepLink[] }[] = [
  {
    title: "Come to a general body meeting",
    body: `No membership required to show up. ${meeting.summary}`,
    links: [{ label: "See the calendar", href: "/events" }],
  },
  {
    title: "Check in at the door",
    body: "Scan the QR code on the presentation screen with the member portal. It is free, takes a few seconds, and earns that event's points toward chapter ranks.",
    links: [{ label: "Open the member portal", href: "/portal/start" }],
  },
  {
    title: "Follow the chapter feeds",
    body: "Room changes, corporate info sessions, and internship postings go out on our feeds first. That is where the week-to-week detail lives.",
    links: [instagram, discord, engage]
      .filter((social) => social !== undefined)
      .map((social) => ({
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

const faqs = faqsById("heritage", "major", "mid-semester");

const stepLink =
  "text-navy decoration-gold hover:text-gold-ink underline decoration-2 underline-offset-4 transition";

function StepLinks({ links }: { links: StepLink[] }) {
  if (links.length === 0) return null;
  return (
    <p className="text-body-sm mt-auto flex flex-wrap gap-x-6 gap-y-1 pt-5 font-semibold">
      {links.map((link) =>
        link.external ? (
          <a
            key={link.href}
            href={link.href}
            target="_blank"
            rel="noopener noreferrer"
            className={`${stepLink} inline-flex min-h-11 items-center`}
          >
            {link.label}
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        ) : (
          <Link
            key={link.href}
            href={link.href}
            className={`${stepLink} inline-flex min-h-11 items-center`}
          >
            {link.label}
          </Link>
        ),
      )}
    </p>
  );
}

export const revalidate = 3600;

export default async function JoinPage() {
  const recruiting = await getCommitteeRecruiting();

  return (
    <>
      <JsonLd data={breadcrumbSchema("Join", "/join")} />
      <JsonLd data={faqSchema(faqs)} />
      <PageHeader
        title="Join SASE GT."
        body="Open to every Georgia Tech student: any major, any year, any background."
      />

      <section aria-labelledby="join-hero-heading" className="px-5 sm:px-6">
        <div className="max-w-content bg-dino-pale dino-hop-host border-navy/10 mx-auto flex flex-col gap-6 overflow-hidden rounded-xl border p-6 sm:flex-row sm:items-center sm:justify-between sm:gap-10 sm:px-12 sm:pt-12 sm:pb-0">
          <div className="sm:pb-12">
            <h2
              id="join-hero-heading"
              className="font-display text-navy text-h2 max-w-[18ch] font-bold text-balance"
            >
              Free, open, and one meeting away.
            </h2>
            <p className="text-ink-muted text-body mt-3 max-w-md leading-relaxed">
              No application and no dues. Sign in to the member portal, then
              show up to any general body meeting.
            </p>
            <div className="mt-6 flex flex-col items-start gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8 sm:gap-y-4">
              <Button
                href={joinHref}
                className="dino-trigger w-full justify-center sm:w-auto"
              >
                Become a member
              </Button>
              <Button href="/events" variant="outline">
                Find the next meeting
              </Button>
            </div>
          </div>
          <SaseDino
            flip
            className="dino-hop -mb-6 h-32 self-end sm:mb-0 sm:h-40 lg:h-48"
          />
        </div>
      </section>

      <Section title="Three steps, none of them hard.">
        <ol role="list" className="grid gap-x-10 gap-y-10 md:grid-cols-3">
          {steps.map((step, i) => (
            <li key={step.title}>
              <Card className="flex h-full flex-col">
                <span
                  aria-hidden="true"
                  className="text-eyebrow tracking-masthead text-gold-ink inline-flex items-center gap-2 font-semibold uppercase"
                >
                  <span className="hex-face bg-gold-bright size-2 shrink-0" />
                  Step 0{i + 1}
                </span>
                <h3 className="font-display text-navy text-h3 mt-4 font-bold">
                  {step.title}
                </h3>
                <p className="text-ink-muted text-body-sm mt-3 leading-relaxed">
                  {step.body}
                </p>
                <StepLinks links={step.links} />
              </Card>
            </li>
          ))}
        </ol>
      </Section>

      {recruiting?.open && (
        <RecruitingGate closesAt={recruiting.closesAt.getTime()}>
          <Section
            title="Want to help run the chapter?"
            lead={`${listNames(recruiting.names)} ${recruiting.names.length === 1 ? "is" : "are"} recruiting for ${recruiting.label}. Membership is still free and does not need this form. Applications close ${recruiting.closesLabel}.`}
          >
            <div className="grid gap-x-12 gap-y-10 md:grid-cols-2">
              {recruiting.committees.map((committee) => (
                <Card key={committee.id} className="h-full">
                  <h3 className="font-display text-navy text-h3 font-bold">
                    {committee.title}
                  </h3>
                  <p className="text-ink-muted text-body-sm mt-3 leading-relaxed">
                    {committee.blurb}
                  </p>
                  <ul className="text-ink-muted text-body-sm mt-5 grid gap-2.5">
                    {committee.responsibilities.map((item) => (
                      <li key={item} className="flex gap-3">
                        <span
                          aria-hidden="true"
                          className="bg-gold-bright mt-2 size-1.5 shrink-0 rounded-full"
                        />
                        <span>{item}</span>
                      </li>
                    ))}
                  </ul>
                </Card>
              ))}
            </div>
            <div className="border-hairline bg-cream mt-10 rounded-xl border p-6 sm:p-8">
              <h3 className="text-eyebrow tracking-masthead text-navy font-semibold uppercase">
                What committee members can expect
              </h3>
              <ul className="text-ink-muted text-body-sm mt-4 grid gap-x-8 gap-y-2.5 sm:grid-cols-2">
                {committeeExpectations.map((item) => (
                  <li key={item} className="flex gap-3">
                    <span
                      aria-hidden="true"
                      className="bg-gold-bright mt-2 size-1.5 shrink-0 rounded-full"
                    />
                    <span>{item}</span>
                  </li>
                ))}
              </ul>
              <div className="border-hairline mt-6 flex flex-col items-start gap-4 border-t pt-6 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
                <p className="text-body-sm text-navy font-semibold">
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
        title="What the year asks of you."
        lead="One recurring commitment and no invoice. Everything else is opt-in, semester by semester."
        layout="split"
      >
        <div className="grid gap-x-12 gap-y-10 sm:grid-cols-2">
          <Card className="flex h-full flex-col">
            <h3 className="font-display text-navy text-h3 font-bold">
              General body meetings
            </h3>
            <dl className="border-hairline mt-5 border-b">
              {meetingRows.map((row) => (
                <div
                  key={row.term}
                  className="border-hairline grid gap-y-1 border-t py-3.5 sm:grid-cols-[5.5rem_1fr] sm:gap-x-6"
                >
                  <dt className="text-eyebrow tracking-masthead text-ink-muted pt-0.5 font-semibold uppercase">
                    {row.term}
                  </dt>
                  <dd className="text-ink text-body-sm">{row.detail}</dd>
                </div>
              ))}
            </dl>
          </Card>

          <Card className="flex h-full flex-col">
            <div className="flex flex-wrap items-center gap-4">
              <h3 className="font-display text-navy text-h3 font-bold">Dues</h3>
              <Badge
                variant="secondary"
                className="text-eyebrow tracking-caps uppercase"
              >
                None
              </Badge>
            </div>
            <p className="text-ink-muted text-body-sm mt-5 leading-relaxed">
              Membership is free: no application, no dues, and no major
              requirement. Chapter points come from showing up, not from paying
              in.
            </p>
            <p className="text-body-sm mt-auto pt-5 font-semibold">
              <Link
                href="/programs"
                className={`${stepLink} inline-flex min-h-11 items-center`}
              >
                See what membership opens up
              </Link>
            </p>
          </Card>
        </div>
      </Section>

      <Section
        title="Before you ask."
        lead="If the answer you need is not here, email the chapter. Someone on the board reads it."
        layout="split"
      >
        <div className="border-hairline border-t">
          {faqs.map((faq) => (
            <Disclosure
              key={faq.q}
              name="faq"
              summary={faq.q}
              className="border-hairline last:border-b"
              summaryClassName="font-display text-navy text-h3 items-center gap-6 rounded-lg -mx-2 px-2 py-5 font-bold hover:bg-cream/60 hover:text-gold-ink transition-colors [&>svg]:size-5 [&>svg]:translate-y-0 [&>svg]:text-navy"
              panelClassName="text-ink-muted text-body max-w-measure pb-6 leading-relaxed"
            >
              {faq.a}
            </Disclosure>
          ))}
        </div>
        <p className="text-body-sm mt-8 font-semibold">
          <Link
            href="/faq"
            className={`${stepLink} inline-flex min-h-11 items-center`}
          >
            More questions and answers
          </Link>
        </p>
      </Section>

      <Section title="Find us here." size="sm">
        <div className="flex flex-col gap-6 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
          <div className="flex flex-wrap items-center gap-x-8 gap-y-3">
            {site.socials.map((social) => (
              <Button
                key={social.id}
                href={social.href}
                variant="outline"
                external
              >
                {social.label}
              </Button>
            ))}
          </div>
          <Button
            href={`mailto:${site.email}`}
            className="w-full justify-center sm:w-auto"
          >
            Email us
          </Button>
        </div>
      </Section>
    </>
  );
}
