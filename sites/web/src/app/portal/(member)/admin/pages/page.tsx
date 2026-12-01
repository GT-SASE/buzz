import type { Metadata } from "next";
import { Suspense } from "react";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { PageList } from "./page-list";

export const metadata: Metadata = { title: "Pages" };

export default function AdminPagesPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminPagesBody />
    </Suspense>
  );
}

function AdminPagesBody() {
  void prefetch(PageService.method.list, {});

  return (
    <HydrateClient>
      <PortalHeader
        title="Pages"
        body="Write a page in Markdown and publish it on the public site at its own URL. Drafts stay hidden until you publish."
      />
      <Section size="sm">
        <PageList />
      </Section>
    </HydrateClient>
  );
}
