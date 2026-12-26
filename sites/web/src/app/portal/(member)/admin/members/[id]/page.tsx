import { auth } from "@buzz/auth";
import type { Metadata } from "next";
import Link from "next/link";
import { cache } from "react";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { page } from "~/app/portal/_components/styles";
import { orNotFound } from "~/app/portal/_lib/missing";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
import { HydrateClient } from "~/rpc/hydrate";
import { load } from "~/rpc/server";
import { memberDetail } from "~/rpc/shapes-a";
import { MemberDetail } from "./member-detail";

// One call fills the page, its title and the client's `useQuery`.
const memberForPage = cache((id: string) =>
  load(MemberService.method.byId, { id }).then(memberDetail),
);

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;

  try {
    const { member } = await memberForPage(id);
    return { title: member.name ?? member.email };
  } catch {
    return { title: "Member" };
  }
}

export default async function AdminMemberPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const [{ member }, session] = await Promise.all([
    orNotFound(memberForPage(id)),
    auth(),
  ]);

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
                <Link href="/portal/admin/members">All members</Link>
              </BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage className="text-navy-deep max-w-[16rem] truncate font-semibold">
                {member.name ?? member.email}
              </BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>

        <MemberDetail
          memberId={id}
          canManageRoles={session?.user.role === "SUPER_ADMIN"}
        />
      </div>
    </HydrateClient>
  );
}
