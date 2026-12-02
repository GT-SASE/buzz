/** A resume is one PDF of this size or less. Go enforces it; the routes check it first. */
export const RESUME_MAX_BYTES = 2 * 1024 * 1024;

const RESUME_MIME = "application/pdf";

/** The same file name Go stores: no directory, no control or reserved character, one ".pdf". */
function sanitizeResumeFileName(name: string) {
  const base = name
    .replace(/^.*[/\\]/, "")
    .trim()
    .replace(/[\u0000-\u001f\u007f]/g, "")
    .replace(/["<>|:*?]/g, "")
    .slice(0, 170);
  const withoutExt = base.replace(/\.pdf$/i, "").trim() || "resume";
  return `${withoutExt}.pdf`;
}

/** The headers of a resume download. */
export function resumeDownloadHeaders(fileName: string) {
  const safe = sanitizeResumeFileName(fileName);
  const encoded = encodeURIComponent(safe);
  // Header values must be Latin-1; the quoted form is an ASCII fallback and
  // the full name travels in filename*.
  const ascii = safe.replace(/[^ -~]/g, "_");
  return {
    "Content-Type": RESUME_MIME,
    "Content-Disposition": `attachment; filename="${ascii}"; filename*=UTF-8''${encoded}`,
    "Cache-Control": "private, no-store",
    "X-Content-Type-Options": "nosniff",
  };
}
