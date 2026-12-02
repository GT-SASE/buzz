import "server-only";

import { HEADSHOT_MAX_UPLOAD_BYTES } from "~/lib/headshot";
import { processImage } from "~/lib/image-upload";

/** What an uploaded page image is stored as. Go's checks and the table CHECK stay at 1048576. */
const PAGE_IMAGE_MAX_STORED_BYTES = 1024 * 1024;
/** Wider images are scaled down to this on upload. The table CHECK allows 1600. */
const PAGE_IMAGE_MAX_WIDTH = 1600;

/** The public URL of an uploaded page image, for Markdown. The id is never reused and the bytes never change. */
export function pageImageUrl(id: string) {
  return `/page-image/${encodeURIComponent(id)}`;
}

/** A page image: scaled down to at most 1600 px wide (never up), WebP. */
export function processPageImage(bytes: Uint8Array) {
  return processImage(bytes, {
    maxUploadBytes: HEADSHOT_MAX_UPLOAD_BYTES,
    maxStoredBytes: PAGE_IMAGE_MAX_STORED_BYTES,
    resize: (image) =>
      image.resize({ width: PAGE_IMAGE_MAX_WIDTH, withoutEnlargement: true }),
    quality: 80,
    noun: "Images",
  });
}
