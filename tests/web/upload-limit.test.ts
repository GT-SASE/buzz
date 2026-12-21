/**
 * The cap on an image upload. Vercel refuses a request body over 4.5 MB with a
 * plain-text 413 before any route runs, so a picker that lets a 4.5 to 5 MB
 * photo through ends in a failed upload with no reason. The cap has to leave
 * room for the multipart envelope, and a 413 that is not JSON is still read as "too large".
 */
import { describe, expect, it } from "bun:test";

const { IMAGE_MAX_UPLOAD_BYTES, IMAGE_TOO_LARGE, uploadFailure } =
  await import("../../sites/web/src/lib/upload-limit");

/** Vercel's request body limit, read as 4.5 million bytes, the smaller reading. */
const VERCEL_BODY_LIMIT = 4_500_000;

describe("the upload cap", () => {
  it("leaves room under Vercel's body limit for the multipart envelope, with the longest file name", async () => {
    const form = new FormData();
    form.set(
      "file",
      new File(
        [new Uint8Array(IMAGE_MAX_UPLOAD_BYTES)],
        `${"n".repeat(251)}.jpg`,
        { type: "image/jpeg" },
      ),
    );
    const body = await new Response(form).arrayBuffer();

    expect(body.byteLength).toBeGreaterThan(IMAGE_MAX_UPLOAD_BYTES);
    expect(body.byteLength).toBeLessThan(VERCEL_BODY_LIMIT);
  });
});

describe("uploadFailure", () => {
  it("says too large for the platform's plain-text 413", async () => {
    const response = new Response("Request Entity Too Large", {
      status: 413,
      headers: { "content-type": "text/plain" },
    });

    expect(await uploadFailure(response, "The upload failed.")).toBe(
      IMAGE_TOO_LARGE,
    );
  });

  it("passes on the route's own sentence", async () => {
    const response = Response.json(
      { error: "That image could not be read." },
      { status: 400 },
    );

    expect(await uploadFailure(response, "The upload failed.")).toBe(
      "That image could not be read.",
    );
  });

  it("falls back when the answer is not JSON, or has no sentence", async () => {
    const html = new Response("<h1>Bad gateway</h1>", { status: 502 });
    const empty = Response.json({}, { status: 500 });

    expect(await uploadFailure(html, "The upload failed.")).toBe(
      "The upload failed.",
    );
    expect(await uploadFailure(empty, "The upload failed.")).toBe(
      "The upload failed.",
    );
  });
});
