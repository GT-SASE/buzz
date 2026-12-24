import {
  Button,
  ClosingBand,
  PageHeader,
  PhotoFrame,
  PillarGrid,
  RuledList,
  Section,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, posterHeading } from "~/components/site/layout";
import { board, missionPillars } from "~/data/content";
import { photos } from "~/data/photos";
import { joinHref } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "About | SASE at Georgia Tech",
    description:
      "SASE at Georgia Tech is the campus chapter of the Society of Asian Scientists and Engineers. Our mission, how the chapter is run, and what a year looks like.",
    path: "/about",
  }),
);

const yearSpine = [
  "A fall kickoff general body meeting",
  "Professional development workshops with industry partners",
  "A new SASE KIN group each semester",
  "A chapter delegation to the SASE National Convention",
  "The spring banquet",
] as const;

/** "President, Internal Vice President, ... and Marketing Director" */
function roleSentence(roles: string[]) {
  const unique = [...new Set(roles)];
  if (unique.length < 2) return unique.join("");
  return `${unique.slice(0, -1).join(", ")}, and ${unique[unique.length - 1]}`;
}

export default function AboutPage() {
  const roles = roleSentence(board.map((member) => member.role));

  return (
    <>
      <JsonLd data={breadcrumbSchema("About", "/about")} />
      <PageHeader
        title="About SASE GT."
        body="The Georgia Tech chapter of the Society of Asian Scientists and Engineers, a national nonprofit serving Asian heritage students and professionals in STEM."
      >
        <PhotoFrame
          photo={photos.workshop}
          priority
          sizes="(min-width: 75rem) 72rem, calc(100vw - 3rem)"
          className={cn(mainSheet, "aspect-[4/3] sm:aspect-[21/9]")}
        />
      </PageHeader>

      <Section title="Our mission.">
        <PillarGrid pillars={missionPillars} />
      </Section>

      <Section tone="pale">
        <div className="grid gap-12 lg:grid-cols-2 lg:gap-14">
          <div className="@container">
            <h2 className={posterHeading}>History.</h2>
            <div className="text-lead mt-6 space-y-5">
              <p>
                SASE was founded nationally in November 2007 to serve Asian
                heritage scientists and engineers.
              </p>
              <p>
                Founded in 2007, the Georgia Tech chapter is one of the oldest
                SASE collegiate chapters in the nation. It is run by an elected
                executive board ({roles}) and its committees. Elections are held
                every spring, and any member can run.
              </p>
            </div>
            <PhotoFrame
              photo={photos.serviceCards}
              sizes="(min-width: 1024px) 36rem, 100vw"
              className="mt-8 aspect-[4/3]"
            />
          </div>
          <div>
            <p className="text-2xl font-black tracking-tight">
              Every year includes:
            </p>
            <RuledList
              items={yearSpine}
              className="mt-4 text-[clamp(1.25rem,2.4vw,1.75rem)] leading-tight tracking-tight [&>li]:py-5 [&>li]:font-black"
            />
            <div className="text-body mt-8 space-y-5">
              <p>
                There are also general body meetings, technical projects,
                service with Atlanta-area students, and socials. The chapter
                hosted the SASE Southeast Regional Conference in 2017 and 2019.
              </p>
              <p>
                Membership is open to all Georgia Tech students regardless of
                major, year, or background.
              </p>
            </div>
          </div>
        </div>
      </Section>

      <ClosingBand
        title="Come to a meeting."
        body="Membership is free and there is no application."
      >
        <Button href={joinHref}>Join SASE</Button>
        <Button href="/programs" variant="frame" className="bg-white">
          See the programs
        </Button>
      </ClosingBand>
    </>
  );
}
