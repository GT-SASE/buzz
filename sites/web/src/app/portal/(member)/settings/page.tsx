import { isOfficerRole } from "@buzz/auth/roles";
import type { Metadata } from "next";
import { Suspense } from "react";

import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
import { requireSession } from "~/app/portal/_lib/session";
import { Toaster } from "~/components/ui/sonner";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import PortalLoading from "../loading";
import { HeadshotSettings } from "./headshot-settings";
import { LeaderboardSettings } from "./leaderboard-settings";
import { ProfileSettings } from "./profile-settings";
import { NotificationSettings } from "./notification-settings";
import { RemoveAccountSettings } from "./remove-account-settings";

export const metadata: Metadata = {
  title: "Settings",
};

export default function SettingsPage() {
  return (
    <Suspense fallback={<PortalLoading />}>
      <SettingsBody />
    </Suspense>
  );
}

async function SettingsBody() {
  const session = await requireSession("/portal/settings");
  await Promise.all([
    prefetch(NotificationService.method.mine, {}),
    prefetch(MemberService.method.leaderboardPreference, {}),
    prefetch(MemberService.method.profile, {}),
    prefetch(HeadshotService.method.mine, {}),
  ]);

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Settings" />
        {/* Each Save keeps its space while hidden, so phones add little. */}
        <div className="mt-8 grid max-w-xl gap-3 sm:gap-10">
          <NotificationSettings />
          <ProfileSettings />
          <LeaderboardSettings />
          <HeadshotSettings
            name={session.user.name ?? session.user.email ?? "Member"}
          />
          <RemoveAccountSettings officer={isOfficerRole(session.user.role)} />
        </div>
      </div>
      <Toaster position="bottom-center" />
    </HydrateClient>
  );
}
