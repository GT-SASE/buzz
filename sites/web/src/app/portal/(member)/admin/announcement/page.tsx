import type { Metadata } from "next";
import { Suspense } from "react";

import { AnnouncementService } from "@buzz/contract/gen/buzz/v1/announcement_pb";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { AnnouncementForm } from "./announcement-form";

export const metadata: Metadata = { title: "Banner" };

export default function AdminAnnouncementPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminAnnouncementBody />
    </Suspense>
  );
}

async function AdminAnnouncementBody() {
  await prefetch(AnnouncementService.method.get, {});

  return (
    <HydrateClient>
      <PortalHeader
        title="Site banner"
        body="Saving a change shows it again to visitors who dismissed it."
      />
      <Section size="sm">
        <AnnouncementForm />
      </Section>
    </HydrateClient>
  );
}
