import {
  Button,
  Eyebrow,
  PageHeader,
  RuledList,
  Section,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet } from "~/components/site/layout";
import { RecruitingGate } from "~/components/site/recruiting-gate";
import { getCommitteeRecruiting } from "~/data/committee-recruiting";
import { committeeExpectations, committees } from "~/data/committees";
import { getLinks } from "~/data/site-content";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Website Team | SASE at Georgia Tech",
    description:
      "Join the SASE at Georgia Tech website team. Build the chapter site and Buzz, the member portal. Any experience level.",
    path: "/website-team",
  }),
);

const team = committees.find((committee) => committee.id === "website")!;

const expectations = committeeExpectations.filter(
  (item) => !item.startsWith("Plan one full event"),
);

export default async function WebsiteTeamPage() {
  const [cycle, { discord }] = await Promise.all([
    getCommitteeRecruiting(),
    getLinks(),
  ]);
  const recruiting =
    cycle?.open && cycle.committees.some(({ id }) => id === "website")
      ? cycle
      : null;

  const notRecruiting = (
    <>
      <Eyebrow tone="muted">Not recruiting right now</Eyebrow>
      <p className="text-lead mt-3">
        The team recruits once a semester. Applications open in the portal when
        the board announces them on Discord.
      </p>
      {discord && (
        <div className="mt-6">
          <Button
            href={discord.href}
            external
            className="w-full justify-center sm:w-auto"
          >
            Join the Discord
          </Button>
        </div>
      )}
    </>
  );

  const status = recruiting ? (
    <RecruitingGate
      closesAt={recruiting.closesAt.getTime()}
      closed={notRecruiting}
    >
      <Eyebrow tone="gold">Recruiting now</Eyebrow>
      <p className="text-lead mt-3">
        {`Applications for ${recruiting.label} close ${recruiting.closesLabel}.`}
      </p>
      <div className="mt-6">
        <Button
          href="/portal/committees?committee=website"
          className="w-full justify-center sm:w-auto"
        >
          Apply in the portal
        </Button>
      </div>
    </RecruitingGate>
  ) : (
    notRecruiting
  );

  return (
    <>
      <JsonLd data={breadcrumbSchema("Website Team", "/website-team")} />
      <PageHeader title="Join the website team." body={team.blurb}>
        <div className={cn(mainSheet, "max-w-measure p-6 sm:p-8")}>
          {status}
        </div>
      </PageHeader>

      <Section layout="split" title="What you do.">
        <ol role="list" className="border-navy-deep border-b-[3px]">
          {team.responsibilities.map((item, index) => (
            <li
              key={item}
              className="border-navy-deep flex items-center gap-5 border-t-[3px] py-6 sm:gap-8"
            >
              <span className="font-poster w-18 shrink-0 text-[3.5rem] leading-none tabular-nums sm:w-28 sm:text-[5rem]">
                {String(index + 1).padStart(2, "0")}
              </span>
              <span className="text-[clamp(1.25rem,2.6vw,2rem)] leading-tight font-black tracking-tight">
                {item}
              </span>
            </li>
          ))}
        </ol>
      </Section>

      <Section tone="pale" layout="split" title="What we expect.">
        <RuledList items={expectations} className="text-lead [&>li]:py-5" />
      </Section>
    </>
  );
}
