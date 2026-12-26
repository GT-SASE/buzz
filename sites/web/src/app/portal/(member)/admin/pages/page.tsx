import type { Metadata } from "next";
import { Suspense } from "react";

import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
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

async function AdminPagesBody() {
  await prefetch(PageService.method.list, {});

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Pages" />
        <div className="mt-5">
          <PageList />
        </div>
      </div>
    </HydrateClient>
  );
}
