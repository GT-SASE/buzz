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
const column = "border-t-2 border-white/40 pt-4 sm:pt-6";
const columnLabel =
  "text-eyebrow max-sm:tracking-caps sm:tracking-masthead font-black text-white/85 uppercase";
// Block and taller than the text needs: these stack, and an inline-block at
// py-1.5 gave a ~34px row on 0.9375rem copy, under the 44px touch target.
const footerLink =
  "group flex min-h-11 items-center justify-between gap-2 rounded-sm py-3 max-sm:py-2.5 font-semibold transition-colors hover:text-white hover:underline hover:underline-offset-4 active:text-gold-bright motion-safe:active:translate-y-px";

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
          className="absolute bottom-full left-5 h-16 sm:left-[max(1.5rem,calc((100%-72rem)/2))] sm:h-20 [body:has([data-not-found])_&]:hidden"
        />
      )}
      <div className="bg-gold-bright h-0.5" />
      <div className="max-w-chrome mx-auto px-5 py-10 sm:px-6 sm:py-16">
        {/* On a phone Explore runs down the left and Connect, then Partner, down
            the right, with no lines between the rows. */}
        <div className="grid grid-cols-2 gap-x-4 gap-y-8 max-sm:grid-rows-[auto_auto_1fr] max-[22.5rem]:grid-cols-[minmax(0,1fr)_minmax(0,1.45fr)] sm:gap-x-12 sm:gap-y-14 md:grid-cols-[1.6fr_1fr_1fr_1.4fr] md:max-lg:gap-x-6 max-sm:[&_li]:border-0">
          <div
            className={`${column} col-span-2 flex flex-col items-start max-sm:border-t-0 max-sm:pt-0 md:col-span-1`}
          >
            <Link
              href="/"
              className="inline-flex min-h-11 items-center rounded-md"
            >
              <Wordmark tone="light" />
            </Link>
            <TextLink
              href={`mailto:${site.email}`}
              tone="gold"
              className="min-h-11 py-3 sm:mt-3"
            >
              {site.email}
            </TextLink>
          </div>

          <div className={`${column} max-sm:row-span-2`}>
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

          <div className={`${column} max-sm:self-start`}>
            <h2 className={columnLabel}>Partner with us</h2>
            <TextLink
              href={packet.href}
              external={packet.external}
              tone="gold"
              className="min-h-11 py-3 sm:mt-4"
            >
              {packet.label}
            </TextLink>
          </div>
        </div>

        <div className="text-eyebrow tracking-caps mt-8 flex flex-col gap-1 border-t-2 border-white/20 pt-5 text-white/75 uppercase sm:mt-16 sm:gap-4 sm:pt-8 lg:flex-row lg:items-center lg:justify-between">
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
