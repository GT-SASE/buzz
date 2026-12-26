import type { Metadata } from "next";
import Link from "next/link";
import { cache } from "react";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
import { page } from "~/app/portal/_components/styles";
import { orNotFound } from "~/app/portal/_lib/missing";
import { HydrateClient } from "~/rpc/hydrate";
import { load } from "~/rpc/server";
import { CommitteeApplication } from "./committee-application";

const applicationForPage = cache((id: string) =>
  load(CommitteeService.method.byId, { id }),
);

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;

  try {
    const row = await applicationForPage(id);
    return { title: row.name ?? row.email };
  } catch {
    return { title: "Application" };
  }
}

export default async function AdminCommitteeApplicationPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  await orNotFound(applicationForPage(id));

  return (
    <HydrateClient>
      <div className={page}>
        <Breadcrumb className="mb-4">
          <BreadcrumbList className="text-ink-muted text-body-sm">
            <BreadcrumbItem>
              <BreadcrumbLink
                asChild
                className="hover:text-navy-deep font-semibold"
              >
                <Link href="/portal/admin/committees">Applications</Link>
              </BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage className="text-navy-deep font-semibold">
                Application
              </BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>

        <CommitteeApplication applicationId={id} />
      </div>
    </HydrateClient>
  );
}
