import { afterAll, afterEach, describe, expect, it } from "bun:test";

import { createBackendClient } from "../../packages/contract/src/client";
import { NotificationService } from "../../packages/contract/src/gen/buzz/v1/notification_pb";
import { ResumeService } from "../../packages/contract/src/gen/buzz/v1/resume_pb";

// A stand-in for the Go service: it records each body and answers with the JSON
// the Go handlers write (protojson: camelCase, bytes as base64, an unset
// message left out, a Timestamp as RFC 3339).
const bodies: Record<string, unknown> = {};
let reply: unknown = {};
const server = Bun.serve({
  port: 0,
  async fetch(req) {
    bodies[new URL(req.url).pathname] = await req.json();
    return Response.json(reply);
  },
});
afterAll(() => server.stop(true));
afterEach(() => {
  reply = {};
});

const options = {
  baseUrl: server.url.origin,
  internalSecret: "s".repeat(32),
};
const pdf = new TextEncoder().encode("%PDF-1.4 test");
const pdfBase64 = Buffer.from(pdf).toString("base64");

describe("NotificationService", () => {
  it("sends both switches as JSON booleans, and false is not left out", async () => {
    reply = { electionEmails: true };
    const client = createBackendClient(NotificationService, options);

    const saved = await client.save({
      eventEmails: false,
      electionEmails: true,
    });

    expect(bodies["/rpc/buzz.v1.NotificationService/Save"]).toEqual({
      eventEmails: false,
      electionEmails: true,
    });
    // Go leaves a false field out of its reply; the client reads it as false.
    expect(saved).toMatchObject({ eventEmails: false, electionEmails: true });
  });
});

describe("ResumeService", () => {
  it("sends the file's bytes as base64", async () => {
    reply = {
      fileName: "cv.pdf",
      byteSize: pdf.byteLength,
      uploadedAt: "2026-09-06T12:00:00Z",
    };
    const client = createBackendClient(ResumeService, options);

    const res = await client.upload({
      fileName: "cv.pdf",
      contentType: "application/pdf",
      data: pdf,
    });

    expect(bodies["/rpc/buzz.v1.ResumeService/Upload"]).toEqual({
      fileName: "cv.pdf",
      contentType: "application/pdf",
      data: pdfBase64,
    });
    expect(res.fileName).toBe("cv.pdf");
    expect(res.byteSize).toBe(pdf.byteLength);
    expect(Number(res.uploadedAt!.seconds) * 1000).toBe(
      Date.parse("2026-09-06T12:00:00Z"),
    );
  });

  it("reads a downloaded file back to the bytes that were stored", async () => {
    reply = { fileName: "cv.pdf", data: pdfBase64 };
    const client = createBackendClient(ResumeService, options);

    const res = await client.download({});
    const asOfficer = await client.downloadMember({ memberId: "member-1" });

    expect(Array.from(res.data)).toEqual(Array.from(pdf));
    expect(asOfficer.fileName).toBe("cv.pdf");
    expect(bodies["/rpc/buzz.v1.ResumeService/DownloadMember"]).toEqual({
      memberId: "member-1",
    });
  });

  it("leaves resume unset for a member who has none, and dated for one who has", async () => {
    const client = createBackendClient(ResumeService, options);

    expect((await client.mine({})).resume).toBeUndefined();

    reply = {
      resume: {
        fileName: "cv.pdf",
        mimeType: "application/pdf",
        byteSize: 1200,
        uploadedAt: "2026-09-06T12:00:00Z",
      },
    };
    const mine = (await client.mine({})).resume;
    expect(mine).toMatchObject({ fileName: "cv.pdf", byteSize: 1200 });
    expect(Number(mine!.uploadedAt!.seconds) * 1000).toBe(
      Date.parse("2026-09-06T12:00:00Z"),
    );
  });
});
