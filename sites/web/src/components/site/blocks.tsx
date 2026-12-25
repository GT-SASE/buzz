import { Badge } from "~/components/ui/badge";
import { InitialDisc } from "~/components/site/brand";
import { inlineLink } from "~/components/site/layout";
import type { BoardMember } from "~/data/content";
import { cn } from "~/lib/utils";

/**
 * One board seat, as a roster row rather than a card with an empty photo frame.
 * An open seat keeps an empty circle: a monogram derived from the role renders
 * "PR" beside a heading that already spells out "President".
 */
export function BoardRow({ member }: { member: BoardMember }) {
  return (
    <li className="border-navy-deep flex items-center gap-x-5 border-t-[3px] py-5">
      {member.name ? (
        <InitialDisc
          label={member.name}
          photo={member.photo}
          className="border-navy-deep text-navy-deep size-16 border-2 ring-0"
        />
      ) : (
        <span
          aria-hidden="true"
          className="border-navy-deep size-16 shrink-0 rounded-full border-2"
        />
      )}
      <div className="min-w-0 flex-1">
        <h3 className="text-[clamp(1.375rem,2.4vw,1.75rem)] leading-tight font-black tracking-tight">
          {member.role}
        </h3>
        <p className="text-body mt-1 flex flex-wrap items-center gap-2">
          {member.name ? (
            [member.name, member.major].filter(Boolean).join(" · ")
          ) : (
            <>
              {member.major}
              <Badge className="bg-gold-bright text-navy-deep text-eyebrow tracking-caps font-bold uppercase">
                Seat open
              </Badge>
            </>
          )}
        </p>
        {member.email && (
          <a
            href={`mailto:${member.email}`}
            className={cn(
              inlineLink,
              "text-body-sm -mb-3 inline-block min-h-11 py-3 break-all",
            )}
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
    <div className="grid gap-x-5 gap-y-10 md:grid-cols-3">
      {pillars.map((pillar) => (
        <div
          key={pillar.title}
          className="settle border-navy-deep @container border-t-[3px] pt-5"
        >
          <h3 className="font-poster text-[length:clamp(1.75rem,13cqi,var(--heading-child))] leading-none">
            {pillar.title}
          </h3>
          <p className="text-body mt-3">{pillar.body}</p>
        </div>
      ))}
    </div>
  );
}
