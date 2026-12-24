import Image from "next/image";

import { cn } from "~/lib/utils";

/**
 * The clip's wire. It is drawn behind the sticker and again in front of it,
 * where `front` cuts off the leg that goes down the back of the card.
 */
function ClipWire({ front = false }: { front?: boolean }) {
  return (
    <svg
      viewBox="0 0 40 96"
      fill="none"
      strokeLinecap="round"
      className={cn(
        "absolute top-[56%] left-[69%] h-[46%] rotate-6",
        front
          ? "drop-shadow-[1px_2px_1px_rgb(0_34_64/0.4)] [clip-path:polygon(0_0,100%_0,100%_21%,80%_21%,80%_100%,0_100%)]"
          : "[clip-path:inset(0_0_42%_0)]",
      )}
    >
      {(
        [
          ["stroke-navy-deep", 7],
          ["stroke-sand", 4.6],
        ] as const
      ).map(([stroke, width]) => (
        <path
          key={stroke}
          d="M28 30 V74 A8 8 0 0 1 12 74 V20 A12 12 0 0 1 36 20 V64"
          className={stroke}
          strokeWidth={width}
        />
      ))}
    </svg>
  );
}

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
      <ClipWire />
      <Image
        src="/brand/sase-dino-sticker.png"
        alt=""
        width={704}
        height={827}
        priority
        sizes="(min-width: 1024px) 150px, (min-width: 640px) 123px, 82px"
        className="dino-swing relative size-full -rotate-4 drop-shadow-[2px_3px_2px_rgb(0_34_64/0.35)]"
      />
      <ClipWire front />
    </div>
  );
}
