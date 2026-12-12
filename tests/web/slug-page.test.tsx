/**
 * /{slug} is a static route with no revalidate of its own and no
 * generateStaticParams: its first render is stored. A database blip during
 * that render must be an error (Next stores nothing and the next request tries
 * again), not notFound(), which Next would store as a 404 for a page that
 * exists.
 */
import {
  afterAll,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  mock,
} from "bun:test";

mock.module("server-only", () => ({}));
mock.module("next/cache", () => ({
  unstable_cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A) =>
      fn(...args),
}));

// What next/navigation throws: Next turns this error into the 404 response.
const NOT_FOUND = "NEXT_HTTP_ERROR_FALLBACK;404";
mock.module("next/navigation", () => ({
  notFound: () => {
    throw Object.assign(new Error(NOT_FOUND), { digest: NOT_FOUND });
  },
  permanentRedirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const BLIP = "connect ECONNREFUSED 127.0.0.1:5432";
const query = mock(async (..._args: unknown[]): Promise<unknown> => {
  throw new Error(BLIP);
});
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const { default: PublishedPage, generateMetadata } =
  await import("../../sites/web/src/app/(marketing)/[slug]/page");

const savedUrl = process.env.DATABASE_URL;
beforeAll(() => {
  process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
});
afterAll(() => {
  if (savedUrl === undefined) delete process.env.DATABASE_URL;
  else process.env.DATABASE_URL = savedUrl;
});
beforeEach(() => {
  query.mockReset();
});

const params = (slug: string) => ({ params: Promise.resolve({ slug }) });

describe("/{slug} while the database is down", () => {
  beforeEach(() => {
    query.mockImplementation(async () => {
      throw new Error(BLIP);
    });
  });

  it("fails the render instead of answering 404", async () => {
    await expect(PublishedPage(params("spring-recruiting"))).rejects.toThrow(
      BLIP,
    );
  });

  it("fails the metadata instead of dropping the page's title", async () => {
    await expect(generateMetadata(params("spring-recruiting"))).rejects.toThrow(
      BLIP,
    );
  });
});

describe("/{slug} for a slug nobody published", () => {
  it("is a 404", async () => {
    query.mockImplementation(async () => ({ rows: [] }));
    await expect(PublishedPage(params("no-such-page"))).rejects.toMatchObject({
      digest: NOT_FOUND,
    });
  });
});

describe("/{slug} for a published page", () => {
  it("renders it", async () => {
    query.mockImplementation(async () => ({
      rows: [{ title: "Spring", description: "About it", body: "Hello" }],
    }));
    const page = await PublishedPage(params("spring-recruiting"));
    expect(page).toBeTruthy();
    expect(await generateMetadata(params("spring-recruiting"))).toMatchObject({
      title: { absolute: "Spring | SASE at Georgia Tech" },
      description: "About it",
    });
  });
});
