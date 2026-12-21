import { Button, CtaPanel, PageHeader, Section } from "~/components/site";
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
    lead: "Showing up, earning points, the digest, and corporate sponsorship.",
    items: faqs.filter((faq) => !joiningIds.has(faq.id)),
  },
] as const;

export default function FaqPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("FAQ", "/faq")} />
      <JsonLd data={faqSchema(faqs)} />
      <PageHeader
        title="Questions, answered."
        body="How to join, what it costs, when we meet, what to bring, and how points work."
      />

      <div className="px-5 sm:px-6">
        <nav
          aria-label="FAQ topics"
          className="max-w-content mx-auto flex flex-wrap gap-x-6 gap-y-2 pb-2"
        >
          {faqGroups.map((group) => (
            <a
              key={group.id}
              href={`#${group.id}`}
              className="text-navy decoration-gold hover:text-gold-ink text-body-sm inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition"
            >
              {group.title}
            </a>
          ))}
          <a
            href="#still-stuck"
            className="text-ink-muted hover:text-navy text-body-sm inline-flex min-h-11 items-center font-medium underline underline-offset-4 transition"
          >
            Still stuck?
          </a>
        </nav>
      </div>

      {faqGroups.map((group) => (
        <Section
          key={group.id}
          id={group.id}
          size="sm"
          layout="split"
          title={group.title}
          lead={group.lead}
        >
          <div className="border-hairline border-t">
            {group.items.map((faq) => (
              <Disclosure
                key={faq.id}
                id={faq.id}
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
        </Section>
      ))}

      <Section id="still-stuck" size="sm">
        <CtaPanel
          title="Still stuck?"
          body="Email the chapter or drop a question in Discord. Someone on the board reads both."
        >
          <Button href={`mailto:${site.email}`} variant="solid">
            Email {site.email}
          </Button>
          <Button href="/discord" variant="ghost">
            Ask on Discord
          </Button>
          <Button href={joinHref} variant="ghost">
            Join SASE
          </Button>
        </CtaPanel>
      </Section>
    </>
  );
}
