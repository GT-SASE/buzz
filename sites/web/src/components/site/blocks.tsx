import { Badge } from "~/components/ui/badge";
import { InitialDisc } from "~/components/site/brand";
import type { BoardMember } from "~/data/content";
import { cn } from "~/lib/utils";

/**
 * One board seat, as a roster row rather than a card with an empty photo frame.
 * The disc waits for a real name: a monogram derived from the role renders "PR"
 * beside a heading that already spells out "President".
 */
export function BoardRow({ member }: { member: BoardMember }) {
  return (
    <li
      className={cn(
        "border-hairline border-b transition-colors duration-200",
        member.email && "hover:bg-cream",
      )}
    >
      <div className="flex flex-wrap items-center gap-x-5 gap-y-3 px-4 py-5 sm:px-6">
        {member.name && (
          <InitialDisc label={member.name} photo={member.photo} />
        )}
        <div className="min-w-0 flex-1">
          <h3 className="font-display text-navy text-h3 font-bold">
            {member.role}
          </h3>
          <p className="text-ink-muted text-body-sm mt-1 flex flex-wrap items-center gap-2">
            {member.name ? (
              [member.name, member.major].filter(Boolean).join(" · ")
            ) : (
              <>
                {member.major}
                <Badge
                  variant="secondary"
                  className="text-eyebrow tracking-caps uppercase"
                >
                  Seat open
                </Badge>
              </>
            )}
          </p>
        </div>
        {member.email && (
          <a
            href={`mailto:${member.email}`}
            className="text-navy decoration-gold hover:text-gold-ink active:text-navy-deep text-body-sm min-h-11 rounded-sm py-3 font-semibold break-all underline decoration-2 underline-offset-4 transition-colors"
          >
            {member.email}
          </a>
        )}
      </div>
    </li>
  );
}

/** The three mission pillars. Used on /about. */
export function PillarGrid({
  pillars,
}: {
  pillars: readonly { title: string; body: string }[];
}) {
  return (
    <div className="grid gap-x-10 gap-y-10 md:grid-cols-3">
      {pillars.map((pillar) => (
        <div key={pillar.title}>
          <p aria-hidden="true" className="hex-face bg-gold-bright size-3" />
          <span className="bg-gold/40 mt-4 block h-px w-full" />
          <h3 className="font-display text-navy text-h3 mt-5 font-bold">
            {pillar.title}
          </h3>
          <p className="text-ink-muted text-body mt-2">{pillar.body}</p>
        </div>
      ))}
    </div>
  );
}
