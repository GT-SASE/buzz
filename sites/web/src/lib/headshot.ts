import "server-only";

import { processImage } from "~/lib/image-upload";

/** What a board member may upload: the file as sent, before it is resized. */
export const HEADSHOT_MAX_UPLOAD_BYTES = 5 * 1024 * 1024;

/** The stored image, a 400 px square WebP. Go's checks and the table CHECK stay at 204800. */
const HEADSHOT_MAX_STORED_BYTES = 200 * 1024;
const HEADSHOT_SIZE = 400;

/** A board headshot: always a small square WebP. */
export function processHeadshot(bytes: Uint8Array) {
  return processImage(bytes, {
    maxUploadBytes: HEADSHOT_MAX_UPLOAD_BYTES,
    maxStoredBytes: HEADSHOT_MAX_STORED_BYTES,
    resize: (image) =>
      image.resize(HEADSHOT_SIZE, HEADSHOT_SIZE, {
        fit: "cover",
        position: "attention",
      }),
    quality: 82,
    noun: "Photos",
  });
}
