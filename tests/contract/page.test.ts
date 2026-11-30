import { afterAll, afterEach, describe, expect, it } from "bun:test";
import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";

import {
  fromLegacy,
  toLegacyResponse,
} from "../../packages/api/src/backend/legacy";
import { createBackendClient } from "../../packages/contract/src/client";
import {
  PageService,
  PageServiceListResponseSchema,
  PageServiceUploadImageRequestSchema,
  PageServiceVersionsResponseSchema,
  PageVersionState,
} from "../../packages/contract/src/gen/buzz/v1/page_pb";

// A stand-in for the Go service: it records each body and answers with the JSON
// the Go handlers write (protojson: camelCase, bytes as base64, an unset
// message or optional field left out, an enum by its full name, a Timestamp as
// RFC 3339).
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

const client = () =>
  createBackendClient(PageService, {
    baseUrl: server.url.origin,
    internalSecret: "s".repeat(32),
  });

describe("PageService on the wire", () => {
  it("sends an image's bytes as base64, which is how the web app uploads one", async () => {
    reply = { id: "img-1" };
    const webp = new Uint8Array([0x52, 0x49, 0x46, 0x46, 0, 0, 0, 0, 0x57]);

    const res = await client().uploadImage({
      fileName: "wide.png",
      data: webp,
      width: 1600,
      height: 600,
    });

    expect(bodies["/rpc/buzz.v1.PageService/UploadImage"]).toEqual({
      fileName: "wide.png",
      data: Buffer.from(webp).toString("base64"),
      width: 1600,
      height: 600,
    });
    expect(res.id).toBe("img-1");
  });

  it("sends the editor's fields flat, as the tRPC input was", async () => {
    reply = { number: 2 };

    const res = await client().saveDraft({
      id: "p1",
      slug: "spring-kickoff",
      title: "Spring kickoff",
      description: "",
      body: "Hello",
    });

    // An empty description is the default, so protojson leaves it out.
    expect(bodies["/rpc/buzz.v1.PageService/SaveDraft"]).toMatchObject({
      id: "p1",
      slug: "spring-kickoff",
      title: "Spring kickoff",
      body: "Hello",
    });
    expect(res.number).toBe(2);
  });

  it("reads an unset author and an unpublished version as unset", async () => {
    reply = {
      versions: [
        {
          number: 1,
          slug: "a",
          title: "A",
          createdAt: "2026-02-01T00:00:00Z",
          updatedAt: "2026-02-01T00:00:00Z",
          state: "PAGE_VERSION_STATE_DRAFT",
        },
      ],
    };

    const { versions } = await client().versions({ id: "p1" });

    expect(versions[0]).toMatchObject({
      number: 1,
      state: PageVersionState.DRAFT,
    });
    expect(versions[0]!.publishedAt).toBeUndefined();
    expect(versions[0]!.authorName).toBeUndefined();
    expect(versions[0]!.restoredFrom).toBeUndefined();
  });
});

describe("PageService through the facade", () => {
  const at = new Date("2026-02-01T00:00:00.000Z");

  it("answers `list` as the bare array the procedure returned", () => {
    const res = create(PageServiceListResponseSchema, {
      pages: [
        {
          id: "p1",
          slug: "kickoff",
          title: "Kickoff",
          published: true,
          hasDraft: false,
          updatedAt: timestampFromDate(at),
        },
      ],
    });
    expect(toLegacyResponse(PageServiceListResponseSchema, res)).toEqual([
      {
        id: "p1",
        slug: "kickoff",
        title: "Kickoff",
        published: true,
        hasDraft: false,
        updatedAt: at,
      },
    ]);
    expect(
      toLegacyResponse(
        PageServiceListResponseSchema,
        create(PageServiceListResponseSchema, {}),
      ),
    ).toEqual([]);
  });

  it("answers `versions` as an array whose states are lowercase and whose gaps are null", () => {
    const res = create(PageServiceVersionsResponseSchema, {
      versions: [
        {
          number: 2,
          slug: "kickoff",
          title: "Kickoff",
          createdAt: timestampFromDate(at),
          updatedAt: timestampFromDate(at),
          publishedAt: timestampFromDate(at),
          state: PageVersionState.LIVE,
        },
        {
          number: 1,
          slug: "kickoff",
          title: "Kickoff",
          restoredFrom: 0,
          createdAt: timestampFromDate(at),
          updatedAt: timestampFromDate(at),
          state: PageVersionState.REPLACED,
        },
      ],
    });
    const legacy = toLegacyResponse(PageServiceVersionsResponseSchema, res) as {
      state: string;
      restoredFrom: number | null;
      publishedAt: Date | null;
      authorName: string | null;
    }[];
    expect(legacy.map((v) => v.state)).toEqual(["live", "replaced"]);
    expect(legacy[0]).toMatchObject({
      restoredFrom: null,
      publishedAt: at,
      authorName: null,
    });
    // A restore from version 0 cannot happen, but a set zero is not a gap.
    expect(legacy[1]!.restoredFrom).toBe(0);
    expect(legacy[1]!.publishedAt).toBeNull();
  });

  it("reads the image request's bytes through unchanged", () => {
    const data = new Uint8Array([1, 2, 3]);
    expect(
      fromLegacy(PageServiceUploadImageRequestSchema, {
        fileName: "a.png",
        data,
        width: 1,
        height: 2,
      }),
    ).toEqual({ fileName: "a.png", data, width: 1, height: 2 });
  });
});
