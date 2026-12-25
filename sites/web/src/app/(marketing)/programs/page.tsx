import Image from "next/image";

import {
  Button,
  ClosingBand,
  Icon,
  JumpPills,
  PageHeader,
  PhotoMosaic,
  Section,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { programs } from "~/data/content";
import { programPhotos } from "~/data/photos-home";
import { joinHref } from "~/data/site";
import { getGallery, getPrograms } from "~/data/site-content";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Programs | SASE at Georgia Tech",
    description:
      "Six programs at SASE Georgia Tech: professional development, SASE KIN, technical projects, community service, socials, and national conferences.",
    path: "/programs",
  }),
);

const jumpLinks = programs.map((program) => ({
  href: `#${program.slug}`,
  label: program.title,
}));

export default async function ProgramsPage() {
  const [texts, gallery] = await Promise.all([getPrograms(), getGallery()]);

  return (
    <>
      <JsonLd data={breadcrumbSchema("Programs", "/programs")} />
      <PageHeader title="Our programs" />

      {/* On a phone the pills are one row that runs off the right edge, padded
          so a focus ring is not clipped. */}
      <div className="px-5 pt-6 sm:px-6 sm:pt-8">
        <JumpPills
          label="Programs"
          links={jumpLinks}
          className="max-w-content mx-auto max-sm:-mx-5 max-sm:scroll-px-5 max-sm:[scrollbar-width:none] max-sm:flex-nowrap max-sm:gap-2 max-sm:overflow-x-auto max-sm:px-5 max-sm:py-2"
        />
      </div>

      <Section size="sm">
        <h2 className="sr-only">Programs</h2>
        {texts.map((program, i) => {
          const photo = programPhotos[program.slug];
          return (
            <div
              key={program.slug}
              id={program.slug}
              className="border-navy-deep text-navy-deep grid gap-6 border-t-[3px] py-10 lg:grid-cols-2 lg:items-center lg:gap-14 lg:py-14"
            >
              <div
                className={cn(
                  "border-navy-deep bg-navy-deep relative aspect-[4/3] overflow-hidden rounded-[1.125rem] border-2",
                  i % 2 === 1 && "lg:order-last",
                )}
              >
                {photo ? (
                  <Image
                    src={photo.src}
                    alt=""
                    fill
                    sizes="(min-width: 1280px) 548px, (min-width: 1024px) 50vw, 100vw"
                    loading={i === 0 ? "eager" : undefined}
                    placeholder="blur"
                    className="object-cover"
                    style={{ objectPosition: photo.position }}
                  />
                ) : (
                  <Icon
                    name={program.icon}
                    className="text-gold-bright absolute inset-0 m-auto size-24 lg:size-36"
                  />
                )}
              </div>
              <div className="@container">
                <h3 className="font-poster text-[clamp(2rem,10cqi,3.75rem)] leading-[0.92] break-words">
                  {program.title}
                </h3>
                <p className="text-body mt-5 wrap-anywhere whitespace-pre-line">
                  {program.detail}
                </p>
                {program.slug === "mentorship" && (
                  <Button
                    href="/portal/mentorship"
                    className="mt-6 w-full justify-center sm:w-auto"
                  >
                    Join a SASE KIN group
                  </Button>
                )}
              </div>
            </div>
          );
        })}
      </Section>

      {gallery.photos.length > 0 && (
        <Section tone="pale" title={gallery.heading} lead={gallery.lead}>
          <PhotoMosaic photos={gallery.photos} />
        </Section>
      )}

      <ClosingBand title="Every program starts at a general body meeting.">
        <Button href={joinHref}>Join SASE</Button>
        <Button href="/events" variant="frame" className="bg-white">
          See upcoming events
        </Button>
      </ClosingBand>
    </>
  );
}
