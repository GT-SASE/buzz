import {
  PageVersionState,
  type PageServiceByIdResponse,
  type PageServiceListResponse,
  type PageServiceVersionsResponse,
} from "@buzz/contract/gen/buzz/v1/page_pb";

import { enumMap, toDate, toRequiredDate } from "./common";

const versionState = enumMap([
  [PageVersionState.LIVE, "live"],
  [PageVersionState.PUBLISHED, "published"],
  [PageVersionState.REPLACED, "replaced"],
  [PageVersionState.DRAFT, "draft"],
] as const);

export function toPageList(m: PageServiceListResponse) {
  return m.pages.map((page) => ({
    id: page.id,
    slug: page.slug,
    title: page.title,
    published: page.published,
    hasDraft: page.hasDraft,
    updatedAt: toRequiredDate(page.updatedAt),
  }));
}

/** A page as the editor opens it: what is live, and the draft being worked on. */
export function toPage(m: PageServiceByIdResponse) {
  if (!m.draft) throw new Error("Expected the page's draft.");
  return {
    id: m.id,
    published: m.published,
    liveSlug: m.liveSlug,
    hasDraft: m.hasDraft,
    draft: {
      number: m.draft.number,
      slug: m.draft.slug,
      title: m.draft.title,
      description: m.draft.description,
      body: m.draft.body,
      revision: m.draft.revision,
      updatedAt: toRequiredDate(m.draft.updatedAt),
    },
  };
}
export type Page = ReturnType<typeof toPage>;

export function toVersions(m: PageServiceVersionsResponse) {
  return m.versions.map((version) => ({
    number: version.number,
    slug: version.slug,
    title: version.title,
    restoredFrom: version.restoredFrom ?? null,
    publishedAt: toDate(version.publishedAt),
    updatedAt: toRequiredDate(version.updatedAt),
    authorName: version.authorName ?? null,
    authorEmail: version.authorEmail ?? null,
    state: versionState.name(version.state),
  }));
}
