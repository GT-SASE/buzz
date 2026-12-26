import {
  Button,
  ClosingBand,
  JumpPills,
  PageHeader,
  Section,
} from "~/components/site";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import { site } from "~/data/site";
import { getFaqs } from "~/data/site-content";
import { breadcrumbSchema, faqSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "FAQ | SASE at Georgia Tech",
    description: "Joining, dues, meetings, and points at SASE at Georgia Tech.",
    path: "/faq",
  }),
);

/** The two headings. Which one a question sits under is the officer's choice. */
const headings = [
  { id: "joining", group: "joining", title: "Joining & membership" },
  { id: "chapter-life", group: "chapter", title: "Meetings, points & updates" },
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
    { href: "#still-stuck", label: "Ask us" },
  ];

  return (
    <>
      <JsonLd data={breadcrumbSchema("FAQ", "/faq")} />
      {faqs.length > 0 && <JsonLd data={faqSchema(faqs)} />}
      <PageHeader
        title="Frequently asked questions"
        actions={<JumpPills label="FAQ topics" links={topicLinks} />}
      />

      {faqGroups.map((group, i) => (
        <Section
          key={group.id}
          id={group.id}
          tone={i % 2 === 0 ? "paper" : "pale"}
          layout="split"
          title={group.title}
          // Under the long title, which is set small on a phone.
          className="max-sm:[&_h2]:text-[clamp(1.75rem,8.2vw,2rem)]"
        >
          {group.items.map((faq) => (
            <Disclosure key={faq.id} id={faq.id} name="faq" summary={faq.q}>
              {faq.a}
            </Disclosure>
          ))}
        </Section>
      ))}

      <ClosingBand id="still-stuck" title="Ask us">
        <Button href={`mailto:${site.email}`}>Email {site.email}</Button>
        <Button href="/discord" variant="frame" className="bg-white">
          Discord
        </Button>
      </ClosingBand>
    </>
  );
}
