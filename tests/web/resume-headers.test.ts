import { describe, expect, it } from "bun:test";

import { RESUME_MAX_BYTES, resumeDownloadHeaders } from "~/lib/resume";

describe("resumeDownloadHeaders", () => {
  it.each(["履歴書.pdf", "cv 🚀.pdf"])(
    "builds a valid Response for %s",
    (name) => {
      const headers = resumeDownloadHeaders(name);
      expect(() => new Response("x", { headers })).not.toThrow();
      const disposition = new Response("x", { headers }).headers.get(
        "Content-Disposition",
      );
      expect(disposition).toMatch(/^attachment; filename="[\x20-\x7e]+\.pdf";/);
      const encoded = /filename\*=UTF-8''(.+)$/.exec(disposition ?? "")?.[1];
      expect(decodeURIComponent(encoded ?? "")).toBe(name);
    },
  );

  it("keeps a normal pdf name, and forces one .pdf", () => {
    const name = (file: string) =>
      /filename="([^"]*)"/.exec(
        resumeDownloadHeaders(file)["Content-Disposition"],
      )?.[1];
    expect(name("Ada Lovelace.pdf")).toBe("Ada Lovelace.pdf");
    expect(name("C:\\Users\\ada\\resume.PDF")).toBe("resume.pdf");
    expect(name('bad"name?.docx')).toBe("badname.docx.pdf");
    expect(name("")).toBe("resume.pdf");
  });

  it("is never cached and never sniffed", () => {
    const headers = resumeDownloadHeaders("resume.pdf");
    expect(headers["Content-Type"]).toBe("application/pdf");
    expect(headers["Cache-Control"]).toBe("private, no-store");
    expect(headers["X-Content-Type-Options"]).toBe("nosniff");
  });

  it("states the same limit as Go's two megabytes", () => {
    expect(RESUME_MAX_BYTES).toBe(2 * 1024 * 1024);
  });
});
