import {
  Button,
  Icon,
  PageHeader,
  PhotoMosaic,
  Section,
} from "~/components/site";
import { Disclosure } from "~/components/site/disclosure";
import { JsonLd } from "~/components/site/json-ld";
import { programs } from "~/data/content";
import { seattlePhotos } from "~/data/photos-seattle";
import { joinHref } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Programs | SASE at Georgia Tech",
    description:
      "Six standing programs at SASE Georgia Tech: professional development, SASE KIN, technical projects, community service, socials, and national conferences.",
    path: "/programs",
  }),
);

export default function ProgramsPage() {
  return (
    <>
      <JsonLd data={breadcrumbSchema("Programs", "/programs")} />
      <PageHeader
        title="What a semester here looks like."
        body="Six standing programs run every semester. Members pick as many or as few as they want."
      />

      <Section size="sm">
        <h2 className="sr-only">Programs</h2>
        <div className="rule-heavy border-hairline border-b">
          {programs.map((program) => (
            <Disclosure
              key={program.slug}
              id={program.slug}
              name="programs"
              className="border-hairline rounded-none"
              summaryClassName="[&>svg]:text-gold-ink items-center gap-6 rounded-none py-7"
              // pr-10 clears the summary's chevron so the detail lines up under
              // the summary it expands.
              panelClassName="grid gap-x-16 pb-10 lg:grid-cols-[1.35fr_1fr] lg:pr-10"
              summary={
                <span className="grid min-w-0 flex-1 gap-x-16 gap-y-4 lg:grid-cols-[1.35fr_1fr] lg:items-center">
                  <span className="flex min-w-0 items-center gap-5 sm:gap-8">
                    <span
                      aria-hidden="true"
                      className="hex-face bg-gold-bright size-3 shrink-0"
                    />
                    <Icon
                      name={program.icon}
                      className="text-gold-ink size-7 shrink-0"
                    />
                    <span className="font-display text-navy text-h3 min-w-0 font-bold">
                      {program.title}
                    </span>
                  </span>
                  <span className="text-ink-muted text-body-sm leading-relaxed font-normal">
                    {program.body}
                  </span>
                </span>
              }
            >
              <div className="grid gap-5 lg:col-start-2">
                <p className="text-ink-muted text-body max-w-measure leading-relaxed">
                  {program.detail}
                </p>
                {program.slug === "mentorship" && (
                  <Button
                    href="/portal/mentorship"
                    className="w-full justify-center sm:w-auto"
                  >
                    Join a SASE KIN group
                  </Button>
                )}
              </div>
            </Disclosure>
          ))}
        </div>
      </Section>

      <Section
        title="Seattle, October 2026."
        lead="What a conference trip looks like: the career fair floor, the convention center, and the city in between sessions."
      >
        <PhotoMosaic photos={seattlePhotos} />
      </Section>

      <Section
        size="sm"
        tone="paper"
        title="Pick one and show up."
        lead="Every program starts at a general body meeting."
      >
        <div className="flex flex-col items-stretch gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8 sm:gap-y-5">
          <Button href={joinHref} className="w-full justify-center sm:w-auto">
            Join SASE
          </Button>
          <Button
            href="/events"
            variant="outline"
            className="w-full justify-center sm:w-auto"
          >
            See upcoming events
          </Button>
        </div>
      </Section>
    </>
  );
}
