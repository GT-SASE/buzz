import { ArrowUpRight } from "lucide-react";
import Link from "next/link";

import { TextLink } from "~/components/site/actions";
import { Wordmark } from "~/components/site/brand";
import { SaseDino } from "~/components/site/hive";
import { packetAction, type SponsorPacket } from "~/data/sponsors";
import { cn } from "~/lib/utils";
import { footerLinks, joinHref, navGroups, site } from "~/data/site";

/** Discord already sits under Connect as the invite itself. */
const explore = [
  ...navGroups.filter((group) => group.href !== "/discord"),
  ...footerLinks,
];

// On this ground the near-black --rule would be invisible, so the column
// weight has to come from white instead.
const column = "border-t-2 border-white/40 pt-6";
const columnLabel =
  "text-eyebrow tracking-masthead font-black text-white/85 uppercase";
// Block and taller than the text needs: these stack, and an inline-block at
// py-1.5 gave a ~34px row on 0.9375rem copy, under the 44px touch target.
const footerLink =
  "group flex items-center justify-between gap-2 rounded-sm py-3 font-semibold transition-colors hover:text-white hover:underline hover:underline-offset-4 active:text-gold-bright motion-safe:active:translate-y-px";

export function SiteFooter({
  dino = true,
  socials,
  packet: saved,
}: {
  dino?: boolean;
  socials: readonly { label: string; href: string }[];
  packet: SponsorPacket | null;
}) {
  const packet = packetAction(saved);
  return (
    <footer
      className={cn("bg-navy relative text-white/80", dino && "mt-20 sm:mt-24")}
    >
      {dino && (
        <SaseDino
          flip
          className="absolute bottom-full left-5 h-16 sm:left-[calc(max(0px,(100%-72rem)/2)+1.5rem)] sm:h-20"
        />
      )}
      <div className="bg-gold-bright h-0.5" />
      <div className="max-w-content mx-auto px-5 py-16 sm:px-6">
        <div className="grid gap-x-12 gap-y-14 sm:grid-cols-2 md:grid-cols-[1.6fr_1fr_1fr_1.4fr]">
          <div className={`${column} sm:col-span-2 md:col-span-1`}>
            <Link
              href="/"
              className="inline-flex min-h-11 items-center rounded-md"
            >
              <Wordmark tone="light" />
            </Link>
            <p className="text-body-sm mt-6 max-w-sm leading-relaxed">
              {site.description}
            </p>
            <TextLink
              href={`mailto:${site.email}`}
              tone="gold"
              className="mt-6 min-h-11 py-3"
            >
              {site.email}
            </TextLink>
          </div>

          <div className={column}>
            <h2 className={columnLabel}>Explore</h2>
            <ul className="text-body-sm mt-2 divide-y divide-white/10">
              {explore.map((group) => (
                <li key={group.href}>
                  <Link href={group.href} className={footerLink}>
                    {group.label}
                  </Link>
                </li>
              ))}
            </ul>
          </div>

          {socials.length > 0 && (
            <div className={column}>
              <h2 className={columnLabel}>Connect</h2>
              <ul className="text-body-sm mt-2 divide-y divide-white/10">
                {socials.map((social) => (
                  <li key={social.label}>
                    <a
                      href={social.href}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={footerLink}
                    >
                      <span>
                        {social.label}
                        <span className="sr-only"> (opens in a new tab)</span>
                      </span>
                      <ArrowUpRight
                        aria-hidden="true"
                        className="group-hover:text-gold-bright size-3.5 shrink-0 text-white/45 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:-translate-y-0.5 motion-reduce:transform-none"
                      />
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          )}

          <div className={column}>
            <h2 className={columnLabel}>Partner with us</h2>
            <p className="text-body-sm mt-4 leading-relaxed">
              Recruit Georgia Tech engineers, scientists, and business students.
              Sponsor an info session or a signature event.
            </p>
            <TextLink
              href={packet.href}
              external={packet.external}
              tone="gold"
              className="mt-4 min-h-11 py-3"
            >
              {packet.label}
            </TextLink>
          </div>
        </div>

        <div className="text-eyebrow tracking-caps mt-16 flex flex-col gap-4 border-t-2 border-white/20 pt-8 text-white/75 uppercase lg:flex-row lg:items-center lg:justify-between">
          <div className="flex flex-col gap-1.5 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-6 sm:gap-y-2">
            <p className="font-semibold text-white/85">{site.name}</p>
            <p>Georgia Institute of Technology · Atlanta, GA</p>
          </div>
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <Link
              href="/status"
              className="active:text-gold-bright inline-flex min-h-11 items-center rounded-sm py-3 font-bold transition-colors hover:text-white hover:underline hover:underline-offset-4"
            >
              Status
            </Link>
            <Link
              href={joinHref}
              className="active:text-gold-bright inline-flex min-h-11 items-center rounded-sm py-3 font-bold transition-colors hover:text-white hover:underline hover:underline-offset-4"
            >
              Join SASE
            </Link>
            <p
              className="font-mono text-white/65"
              title={process.env.NEXT_PUBLIC_APP_COMMIT}
            >
              v{process.env.NEXT_PUBLIC_APP_VERSION}
            </p>
          </div>
        </div>
      </div>
    </footer>
  );
}
