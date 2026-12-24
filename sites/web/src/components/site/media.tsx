import Image from "next/image";

import type { Photo } from "~/data/photos";
import { isUploadedImage } from "~/lib/site-content";
import { cn } from "~/lib/utils";

/** A photo that ships with the site, or the address of one an officer added. */
type Picture = { src: Photo["src"] | string; alt: string };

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
  photo: Picture;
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
        // Only a photo imported at build time has a blurred stand-in.
        placeholder={typeof photo.src === "string" ? "empty" : "blur"}
        // An upload is already re-encoded and sized, and Go serves it.
        unoptimized={
          typeof photo.src === "string" && isUploadedImage(photo.src)
        }
        className="object-cover transition-transform duration-700 group-hover:scale-[1.04] motion-reduce:transition-none motion-reduce:group-hover:scale-100"
      />
    </div>
  );
}

/** Asymmetric photo mosaic — deliberately unequal, so it reads as a spread. */
export function PhotoMosaic({ photos }: { photos: readonly Picture[] }) {
  const [lead, ...rest] = photos;
  if (!lead) return null;

  return (
    <div className="grid grid-cols-2 gap-4 lg:grid-cols-4 lg:grid-rows-2">
      <PhotoFrame
        photo={lead}
        sizes="(min-width: 1024px) 50vw, 100vw"
        // The lead takes its height from the two rows beside it, which fewer
        // than three other photos do not fill.
        className={cn(
          "col-span-2 aspect-[16/10]",
          rest.length > 2 && "lg:row-span-2 lg:aspect-auto",
        )}
      />
      {rest.map((photo) => (
        <PhotoFrame
          key={typeof photo.src === "string" ? photo.src : photo.src.src}
          photo={photo}
          sizes="(min-width: 1024px) 25vw, 50vw"
          className="aspect-[4/3]"
        />
      ))}
    </div>
  );
}
