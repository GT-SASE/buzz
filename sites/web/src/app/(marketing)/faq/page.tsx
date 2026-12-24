import {
  Button,
  ClosingBand,
  JumpPills,
  PageHeader,
  Section,
} from "~/components/site";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import { joinHref, site } from "~/data/site";
import { getFaqs } from "~/data/site-content";
import { breadcrumbSchema, faqSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "FAQ | SASE at Georgia Tech",
    description:
      "Answers about SASE at Georgia Tech: how to join, dues, when and where we meet, what to bring, and how chapter points work.",
    path: "/faq",
  }),
);

/** The two headings. Which one a question sits under is the officer's choice. */
const headings = [
  {
    id: "joining",
    group: "joining",
    title: "Joining & membership",
    lead: "Who can join, dues, and starting mid-semester.",
  },
  {
    id: "chapter-life",
    group: "chapter",
    title: "Meetings, points & updates",
    lead: "What to bring, points, the weekly digest, and sponsorship.",
  },
] as const;

export default async function FaqPage() {
  const faqs = await getFaqs();
  const faqGroups = headings
    .map((heading) => ({
      ...heading,
      items: faqs.filter((faq) => faq.group === heading.group),
    }))
    .filter((group) => group.items.length > 0);
  const topicLinks = [
    ...faqGroups.map((group) => ({ href: `#${group.id}`, label: group.title })),
    { href: "#still-stuck", label: "Another question?" },
  ];

  return (
    <>
      <JsonLd data={breadcrumbSchema("FAQ", "/faq")} />
      {faqs.length > 0 && <JsonLd data={faqSchema(faqs)} />}
      <PageHeader
        title="Frequently asked questions."
        body="How to join, what it costs, when we meet, what to bring, and how points work."
        actions={
          <JumpPills label="FAQ topics" links={topicLinks} className="mt-5" />
        }
      />

      {faqGroups.map((group, i) => (
        <Section
          key={group.id}
          id={group.id}
          tone={i % 2 === 0 ? "paper" : "pale"}
          layout="split"
          title={group.title}
          lead={group.lead}
        >
          {group.items.map((faq) => (
            <Disclosure key={faq.id} id={faq.id} name="faq" summary={faq.q}>
              {faq.a}
            </Disclosure>
          ))}
        </Section>
      ))}

      <ClosingBand
        id="still-stuck"
        title="Another question?"
        body="Email the chapter or ask in Discord. The board reads both."
      >
        <Button href={`mailto:${site.email}`}>Email {site.email}</Button>
        <Button href="/discord" variant="frame" className="bg-white">
          Ask on Discord
        </Button>
        <Button href={joinHref} variant="frame" className="bg-white">
          Join SASE
        </Button>
      </ClosingBand>
    </>
  );
}
