import type { Metadata } from "next";
import { Suspense } from "react";

import { AuditService } from "@buzz/contract/gen/buzz/v1/audit_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { PAGE_SIZE } from "./audit-text";
import { AuditView } from "./audit-view";

export const metadata: Metadata = { title: "Audit" };

export default function AdminAuditPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminAuditBody />
    </Suspense>
  );
}

async function AdminAuditBody() {
  await Promise.all([
    prefetch(AuditService.method.log, { limit: PAGE_SIZE, offset: 0 }),
    prefetch(AuditService.method.actors, {}),
  ]);

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Audit" />
        <div className="mt-5">
          <AuditView />
        </div>
      </div>
    </HydrateClient>
  );
}
