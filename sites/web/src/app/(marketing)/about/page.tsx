import {
  Button,
  ClosingBand,
  PageHeader,
  PhotoFrame,
  PillarGrid,
  Section,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, posterHeading } from "~/components/site/layout";
import { missionPillars } from "~/data/content";
import { photos } from "~/data/photos";
import { joinHref } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "About | SASE at Georgia Tech",
    description:
      "SASE at Georgia Tech is the campus chapter of the Society of Asian Scientists and Engineers. Our mission, our history, and how the chapter is run.",
    path: "/about",
  }),
);

export default function AboutPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("About", "/about")} />
      <PageHeader
        title="About SASE GT."
        body="The Georgia Tech chapter of the Society of Asian Scientists and Engineers, a national nonprofit for Asian heritage students and professionals in STEM."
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
                SASE was founded nationally in November 2007. The Georgia Tech
                chapter started that year, one of the oldest in the nation, and
                hosted the SASE Southeast Regional Conference in 2017 and 2019.
              </p>
              <p>
                An elected executive board and its committees run the chapter.
                Every year has a fall kickoff and a spring banquet.
              </p>
            </div>
          </div>
          <PhotoFrame
            photo={photos.serviceCards}
            sizes="(min-width: 1024px) 36rem, 100vw"
            className="aspect-[4/3]"
          />
        </div>
      </Section>

      <ClosingBand title="Come to a meeting.">
        <Button href={joinHref}>Join SASE</Button>
        <Button href="/programs" variant="frame" className="bg-white">
          See the programs
        </Button>
      </ClosingBand>
    </>
  );
}
