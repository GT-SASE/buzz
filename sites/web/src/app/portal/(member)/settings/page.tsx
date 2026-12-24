import { isOfficerRole } from "@buzz/auth/roles";
import type { Metadata } from "next";
import { Suspense } from "react";

import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";

import { PageTitle } from "~/app/portal/_components/page-title";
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
      <div className="mx-auto w-full max-w-lg px-5 pt-5 pb-8 sm:px-6 sm:pt-10">
        <PageTitle
          kicker="Settings"
          title="Your account."
          body="Email, your details and how you show up on the leaderboard. Each section saves on its own."
        />
      </div>
      <NotificationSettings />
      <ProfileSettings />
      <LeaderboardSettings />
      <HeadshotSettings
        name={session.user.name ?? session.user.email ?? "Member"}
      />
      <RemoveAccountSettings officer={isOfficerRole(session.user.role)} />
      <Toaster position="bottom-center" />
    </HydrateClient>
  );
}
