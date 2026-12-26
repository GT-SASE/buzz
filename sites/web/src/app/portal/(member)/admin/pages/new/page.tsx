import type { Metadata } from "next";

import { requireOfficer } from "~/app/portal/_lib/session";
import { page as pageBox } from "~/app/portal/_components/styles";
import { RpcProvider } from "~/rpc/client";
import { PageBreadcrumb } from "../page-breadcrumb";
import { PageEditor } from "../page-editor";

export const metadata: Metadata = { title: "New page" };

export default async function NewPagePage() {
  await requireOfficer("/portal/admin/pages/new");

  return (
    <div className={pageBox}>
      <PageBreadcrumb current="New page" />
      <RpcProvider>
        <PageEditor />
      </RpcProvider>
    </div>
  );
}
