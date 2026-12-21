import { Eyebrow, PageHeader, Section } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { UptimeBoard } from "~/components/site/uptime-board";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { barDays } from "~/lib/uptime";
import { withOwnShareImage } from "~/lib/own-share-image";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Status | SASE at Georgia Tech",
    description:
      "Whether the SASE at Georgia Tech website is up, and its uptime over the last 90 days.",
    path: "/status",
  }),
);

export default function StatusPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("Status", "/status")} />
      <PageHeader
        title="Site status."
        body="Live availability, response times, and 90-day uptime history for the SASE at Georgia Tech website and member portal."
      />

      <Section size="sm">
        <UptimeBoard
          responseHeading={
            <Eyebrow as="h3" className="mt-12 sm:mt-16">
              Response time, last 24 hours
            </Eyebrow>
          }
          dailyHeading={
            <Eyebrow as="h3" className="mt-12 sm:mt-16">
              Daily uptime, last {barDays} days
            </Eyebrow>
          }
        />
      </Section>
    </>
  );
}
