import Image from "next/image";

import type { Photo } from "~/data/photos";
import { cn } from "~/lib/utils";

/**
 * A chapter photo. The caller sizes the frame and this fills it. `sizes` is not
 * optional: with `fill`, omitting it makes Next request a 100vw source for a
 * tile that may render at 300px.
 *
 * `priority` is for the one photo above the fold. Next 16 only turns it into an
 * eager load plus a preload link; the browser still ranks that fetch below
 * scripts and CSS unless the tag says `fetchpriority="high"`.
 */
export function PhotoFrame({
  photo,
  sizes,
  className,
  priority = false,
}: {
  photo: Photo;
  sizes: string;
  className?: string;
  priority?: boolean;
}) {
  return (
    <div
      className={cn(
        "bg-sand group border-navy-deep relative overflow-hidden rounded-[1.125rem] border-2",
        className,
      )}
    >
      <Image
        src={photo.src}
        alt={photo.alt}
        fill
        sizes={sizes}
        priority={priority}
        fetchPriority={priority ? "high" : undefined}
        placeholder="blur"
        className="object-cover transition-transform duration-700 group-hover:scale-[1.04] motion-reduce:transition-none motion-reduce:group-hover:scale-100"
      />
    </div>
  );
}

/** Asymmetric photo mosaic — deliberately unequal, so it reads as a spread. */
export function PhotoMosaic({ photos }: { photos: readonly Photo[] }) {
  const [lead, ...rest] = photos;
  if (!lead) return null;

  return (
    <div className="grid grid-cols-2 gap-4 lg:grid-cols-4 lg:grid-rows-2">
      <PhotoFrame
        photo={lead}
        sizes="(min-width: 1024px) 50vw, 100vw"
        className="col-span-2 aspect-[16/10] lg:row-span-2 lg:aspect-auto"
      />
      {rest.map((photo) => (
        <PhotoFrame
          key={photo.alt}
          photo={photo}
          sizes="(min-width: 1024px) 25vw, 50vw"
          className="aspect-[4/3]"
        />
      ))}
    </div>
  );
}
