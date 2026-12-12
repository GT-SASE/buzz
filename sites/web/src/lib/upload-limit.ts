/**
 * The most one image upload may weigh (a board photo, a page image), read by
 * the pickers and by the routes that check the file again. No `server-only`
 * import, so a client component can share it.
 *
 * Vercel refuses a request body over 4.5 MB before the route runs, and answers
 * in plain text. The body is the file plus its multipart envelope (boundary and
 * part headers, well under 1 KB), so the cap leaves the rest of the 4.5 MB free.
 */
export const IMAGE_MAX_UPLOAD_MB = 4;
export const IMAGE_MAX_UPLOAD_BYTES = IMAGE_MAX_UPLOAD_MB * 1024 * 1024;

/** What a member or officer is told about an image over the cap. */
export const IMAGE_TOO_LARGE = `That image is too large. Choose one under ${IMAGE_MAX_UPLOAD_MB} MB.`;

/**
 * The sentence for an upload route's failed answer. A 413 is the platform
 * refusing the body, with no JSON in it, so the status alone says why. Any other
 * answer is the route's own `{ error }`, or `fallback` when it is not JSON.
 */
export async function uploadFailure(
  response: Response,
  fallback: string,
): Promise<string> {
  if (response.status === 413) return IMAGE_TOO_LARGE;
  const body = (await response.json().catch(() => null)) as {
    error?: unknown;
  } | null;
  return typeof body?.error === "string" ? body.error : fallback;
}
