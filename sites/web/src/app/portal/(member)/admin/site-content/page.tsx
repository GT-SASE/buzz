import type { Metadata } from "next";
import { Suspense } from "react";

import { SiteContentService } from "@buzz/contract/gen/buzz/v1/site_content_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
import { siteContentDefaults } from "~/data/site-content";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { SiteContentEditor } from "./site-content-editor";

export const metadata: Metadata = { title: "Site content" };

export default function AdminSiteContentPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminSiteContentBody />
    </Suspense>
  );
}

async function AdminSiteContentBody() {
  // Waited for, so the server draws the forms the browser hydrates.
  await Promise.all(
    Object.keys(siteContentDefaults).map((section) =>
      prefetch(SiteContentService.method.get, { section }),
    ),
  );

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Site content" />
        <div className="mt-5">
          <SiteContentEditor defaults={siteContentDefaults} />
        </div>
      </div>
    </HydrateClient>
  );
}
