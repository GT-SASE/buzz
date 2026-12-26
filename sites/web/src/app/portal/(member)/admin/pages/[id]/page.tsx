import type { Metadata } from "next";
import { cache } from "react";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { requireOfficer } from "~/app/portal/_lib/session";
import { page as pageBox } from "~/app/portal/_components/styles";
import { HydrateClient } from "~/rpc/hydrate";
import { orNotFound } from "~/app/portal/_lib/missing";
import { load } from "~/rpc/server";
import { PageBreadcrumb } from "../page-breadcrumb";
import { PageEditor } from "../page-editor";

const pageForEditor = cache((id: string) =>
  load(PageService.method.byId, { id }),
);

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;

  try {
    const page = await pageForEditor(id);
    return { title: page.draft?.title };
  } catch {
    return { title: "Page" };
  }
}

export default async function EditPagePage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  await requireOfficer(`/portal/admin/pages/${id}`);
  const page = await orNotFound(pageForEditor(id));

  return (
    <HydrateClient>
      <div className={pageBox}>
        <PageBreadcrumb current={page.draft?.title ?? "Page"} />
        <PageEditor pageId={id} />
      </div>
    </HydrateClient>
  );
}
