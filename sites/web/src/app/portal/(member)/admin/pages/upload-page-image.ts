import {
  IMAGE_MAX_UPLOAD_BYTES,
  IMAGE_TOO_LARGE,
  uploadFailure,
} from "~/lib/upload-limit";

const FAILED = "The upload failed.";

/** The types `/api/admin/page-image` takes, for a file picker's `accept`. */
export const PAGE_IMAGE_TYPES = "image/jpeg,image/png,image/webp";

/**
 * Sends one picture to Go's page-image route and answers the address it is
 * served at, `/page-image/{id}`, or the sentence to show the officer. The page
 * editor and the site content forms share it.
 */
export async function uploadPageImage(
  file: File,
): Promise<{ url: string } | { error: string }> {
  if (file.size > IMAGE_MAX_UPLOAD_BYTES) return { error: IMAGE_TOO_LARGE };
  try {
    const form = new FormData();
    form.set("file", file);
    const response = await fetch("/api/admin/page-image", {
      method: "POST",
      body: form,
    });
    if (!response.ok) {
      return { error: await uploadFailure(response, FAILED) };
    }
    const { url } = (await response.json()) as { url?: string };
    return url ? { url } : { error: FAILED };
  } catch {
    return { error: FAILED };
  }
}
