import Image from "next/image";

import { cn } from "~/lib/utils";

/**
 * The mascot as a die-cut sticker, paper-clipped to the top edge of a card. Put
 * it first in a `relative` card and give it a height and a side; the card needs
 * top padding for the part that hangs over it. It swings on the clip while the
 * `.dino-trigger` in the same `.dino-hop-host` is hovered, focused or pressed.
 */
export function ClippedDino({ className }: { className?: string }) {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute top-0 aspect-[704/827] -translate-y-[84%] select-none",
        className,
      )}
    >
      <Image
        src="/brand/sase-dino-sticker.png"
        alt=""
        width={704}
        height={827}
        priority
        sizes="(min-width: 1024px) 150px, (min-width: 640px) 123px, 82px"
        className="dino-swing size-full -rotate-4 drop-shadow-[2px_3px_2px_rgb(0_34_64/0.35)]"
      />
      {/* One wire, bent three times. The card and the sticker sit between its
          loops, so only the front of it shows. */}
      <svg
        viewBox="0 0 40 96"
        fill="none"
        strokeLinecap="round"
        className="absolute top-[60%] left-[66%] h-[46%] rotate-6 overflow-visible drop-shadow-[1px_2px_1px_rgb(0_34_64/0.4)]"
      >
        {[
          ["stroke-navy-deep", 7],
          ["stroke-sand", 4.6],
        ].map(([stroke, width]) => (
          <path
            key={stroke}
            d="M28 26 V72 A8 8 0 0 1 12 72 V20 A12 12 0 0 1 36 20 V76 A16 16 0 0 1 4 76 V30"
            className={String(stroke)}
            strokeWidth={width}
          />
        ))}
      </svg>
    </div>
  );
}
