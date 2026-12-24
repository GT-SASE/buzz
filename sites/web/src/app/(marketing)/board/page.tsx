import {
  BoardRow,
  Button,
  ClosingBand,
  PageHeader,
  PhotoFrame,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, sheet } from "~/components/site/layout";
import { getBoard } from "~/data/board";
import { photos } from "~/data/photos";
import { site } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Board | SASE at Georgia Tech",
    description:
      "The elected executive board of SASE at Georgia Tech, what each officer handles, and how to reach them.",
    path: "/board",
  }),
);

export default async function BoardPage() {
  const board = await getBoard();
  const openSeats = board.filter((member) => !member.name).length;

  return (
    <>
      <JsonLd data={breadcrumbSchema("Board", "/board")} />
      <PageHeader
        title="Meet the board."
        body="The students who run SASE GT. Email us with any question."
      >
        <PhotoFrame
          photo={photos.boardPortrait}
          priority
          sizes="(min-width: 75rem) 72rem, calc(100vw - 3rem)"
          className={cn(mainSheet, "aspect-[16/9] sm:aspect-[21/9]")}
        />
      </PageHeader>

      <Section
        title="Executive board."
        lead="Elected each spring by members in the portal. Every role is open to any Georgia Tech student."
      >
        {openSeats > 0 && (
          <div
            role="note"
            className={cn(sheet, "max-w-measure mb-10 p-6 sm:p-8")}
          >
            <p className="text-2xl leading-tight font-black tracking-tight">
              {openSeats === board.length
                ? "Members elect the board each spring."
                : "Some seats are still open."}
            </p>
            <p className="text-body mt-3">
              {openSeats} of {board.length} roles are open. Any Georgia Tech
              student can run for them.
            </p>
            <TextLink href="/join" className="text-navy-deep mt-2 font-bold">
              Get involved
            </TextLink>
          </div>
        )}

        {/* A roster, not a grid of empty headshot frames. */}
        <ul role="list" className="lg:grid lg:grid-cols-2 lg:gap-x-10">
          {board.map((member) => (
            <BoardRow key={member.name ?? member.role} member={member} />
          ))}
        </ul>
      </Section>

      <ClosingBand
        title="Not sure who to ask?"
        body="This address goes to the whole board."
      >
        <Button href={`mailto:${site.email}`}>Email the board</Button>
      </ClosingBand>
    </>
  );
}
