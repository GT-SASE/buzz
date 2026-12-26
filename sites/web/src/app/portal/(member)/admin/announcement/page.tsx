import type { Metadata } from "next";
import { Suspense } from "react";

import { AnnouncementService } from "@buzz/contract/gen/buzz/v1/announcement_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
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
      <div className={page}>
        <PageTitle title="Site banner" />
        <div className="mt-5">
          <AnnouncementForm />
        </div>
      </div>
    </HydrateClient>
  );
}
