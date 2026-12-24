import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { Suspense } from "react";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { requireOfficer } from "~/app/portal/_lib/session";
import { Section } from "~/components/site";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { HandoverList } from "./handover-list";

export const metadata: Metadata = { title: "Officer handover" };

export default function HandoverPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <HandoverBody />
    </Suspense>
  );
}

async function HandoverBody() {
  const session = await requireOfficer("/portal/admin/handover");
  // Go refuses the call to anyone else; this saves showing them a refusal.
  if (session.user.role !== "SUPER_ADMIN") redirect("/portal/admin");
  void prefetch(MemberService.method.handover, {});

  return (
    <HydrateClient>
      <PortalHeader
        title="Officer handover"
        body="Run this after an election: give the winners officer access and remove it from people who have left. Review notes are advice. Nothing changes until you confirm it."
      />
      <Section size="sm">
        <HandoverList viewerId={session.user.id} />
      </Section>
    </HydrateClient>
  );
}
