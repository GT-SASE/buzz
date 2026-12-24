import { PageHeader, Section } from "~/components/site";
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

const heading =
  "border-navy-deep mt-12 border-t-[3px] pt-5 text-2xl leading-tight font-black tracking-tight sm:mt-16";

export default function StatusPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("Status", "/status")} />
      <PageHeader
        title="Site status."
        body="Live availability, response times, and 90-day uptime history for the SASE at Georgia Tech website and member portal."
      />

      <Section className="text-navy-deep">
        <UptimeBoard
          responseHeading={
            <h3 className={heading}>Response time, last 24 hours</h3>
          }
          dailyHeading={
            <h3 className={heading}>Daily uptime, last {barDays} days</h3>
          }
        />
      </Section>
    </>
  );
}
