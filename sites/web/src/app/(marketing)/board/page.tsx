import {
  BoardRow,
  Button,
  CtaPanel,
  PageHeader,
  PhotoFrame,
  Section,
  TextLink,
} from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { getBoard } from "~/data/board";
import { photos } from "~/data/photos";
import { site } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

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
        body="The students who run SASE GT. Reach out to any of us. We would rather answer a question than have you guess."
      />

      <Section size="sm">
        <PhotoFrame
          photo={photos.boardPortrait}
          priority
          sizes="(min-width: 75rem) 72rem, calc(100vw - 3rem)"
          className="aspect-[16/9] sm:aspect-[21/9]"
        />
      </Section>

      <Section
        size="sm"
        title="Executive board."
        lead="Elected each spring by members in the portal. Every role is open to any Georgia Tech student."
      >
        {openSeats > 0 && (
          <Alert
            role="note"
            className="border-hairline bg-cream border-t-gold max-w-measure mb-10 gap-y-3 rounded-xl border-t-2 px-6 py-7"
          >
            <AlertTitle className="font-display text-navy text-h3 line-clamp-none font-bold">
              {openSeats === board.length
                ? "The roster is set at spring elections."
                : "Some seats are still open."}
            </AlertTitle>
            <AlertDescription className="text-ink-muted text-body-sm gap-3 leading-relaxed">
              <p>
                {openSeats} of {board.length} roles have no name announced yet.
                Those rows are open seats, not missing data. Every one of them
                is a position a Georgia Tech student can run for.
              </p>
              <TextLink href="/join">Get involved</TextLink>
            </AlertDescription>
          </Alert>
        )}

        {/* A roster, not a grid of empty headshot frames. */}
        <ul
          role="list"
          className="border-hairline border-t lg:grid lg:grid-cols-2 lg:gap-x-10"
        >
          {board.map((member) => (
            <BoardRow key={member.name ?? member.role} member={member} />
          ))}
        </ul>
      </Section>

      <Section size="sm">
        <CtaPanel
          title="Not sure who to ask?"
          body="One address reaches the whole board. Questions about joining, partnering, or a specific program all land in the same inbox."
        >
          <Button href={`mailto:${site.email}`} variant="solid">
            Email the board
          </Button>
        </CtaPanel>
      </Section>
    </>
  );
}
