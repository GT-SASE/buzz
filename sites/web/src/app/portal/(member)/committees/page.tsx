import type { Metadata } from "next";
import { Suspense } from "react";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { requireSession } from "~/app/portal/_lib/session";
import { getLinks } from "~/data/site-content";
import { Toaster } from "~/components/ui/sonner";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import PortalLoading from "../loading";
import { CommitteeApplyForm } from "./committee-apply-form";

export const metadata: Metadata = {
  title: "Committees",
};

export default function CommitteeApplyPage() {
  return (
    <Suspense fallback={<PortalLoading />}>
      <CommitteeApplyBody />
    </Suspense>
  );
}

async function CommitteeApplyBody() {
  await requireSession("/portal/committees");
  void prefetch(CommitteeService.method.mine, {});
  const { committeeDiscord } = await getLinks();

  return (
    <HydrateClient>
      <CommitteeApplyForm discordHref={committeeDiscord} />
      <Toaster position="bottom-center" />
    </HydrateClient>
  );
}
