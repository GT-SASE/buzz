import {
  Button,
  ClosingBand,
  JumpPills,
  PageHeader,
  Section,
} from "~/components/site";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import { faqs } from "~/data/faq";
import { joinHref, site } from "~/data/site";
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

const joiningIds = new Set([
  "join",
  "cost",
  "heritage",
  "major",
  "mid-semester",
]);

const faqGroups = [
  {
    id: "joining",
    title: "Joining & membership",
    lead: "Who can join, dues, and starting mid-semester.",
    items: faqs.filter((faq) => joiningIds.has(faq.id)),
  },
  {
    id: "chapter-life",
    title: "Meetings, points & updates",
    lead: "What to bring, points, the weekly digest, and sponsorship.",
    items: faqs.filter((faq) => !joiningIds.has(faq.id)),
  },
] as const;

const topicLinks = [
  ...faqGroups.map((group) => ({ href: `#${group.id}`, label: group.title })),
  { href: "#still-stuck", label: "Another question?" },
];

export default function FaqPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("FAQ", "/faq")} />
      <JsonLd data={faqSchema(faqs)} />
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
