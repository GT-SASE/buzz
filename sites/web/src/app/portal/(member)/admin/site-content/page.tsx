import type { Metadata } from "next";
import { Suspense } from "react";

import { SiteContentService } from "@buzz/contract/gen/buzz/v1/site_content_pb";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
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
      <PortalHeader
        title="Site content"
        body="The text on the public pages. Open a section, change it, and save: the site shows it on the next visit."
      />
      <Section size="sm">
        <SiteContentEditor defaults={siteContentDefaults} />
      </Section>
    </HydrateClient>
  );
}
