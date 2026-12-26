"use client";

import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";

// ui-sdk styles these in the lowest layer, so each rule it sets is set again.
const tab =
  "text-ink-muted hover:text-navy data-[selected]:border-navy data-[selected]:text-navy -mb-0.5 flex h-auto min-h-[2.875rem] justify-center border-b-[3px] border-transparent px-1 text-[0.9375rem] font-bold data-[selected]:font-extrabold";
const panel = "pt-1 text-base";

/**
 * The home's three lists, one at a time. Every panel stays mounted, so the
 * server's rows are in the first HTML and an RSVP survives a tab change.
 */
export function HomeTabs({
  upcoming,
  checkIns,
  leaderboard,
}: {
  upcoming: React.ReactNode;
  checkIns: React.ReactNode;
  leaderboard: React.ReactNode;
}) {
  return (
    <Tabs defaultValue="upcoming">
      <TabsList
        aria-label="Activity"
        className="border-sand grid grid-cols-3 border-b-2"
      >
        <TabsTab value="upcoming" className={tab}>
          Upcoming
        </TabsTab>
        <TabsTab value="check-ins" className={tab}>
          Check-ins
        </TabsTab>
        <TabsTab value="leaderboard" className={tab}>
          Leaderboard
        </TabsTab>
      </TabsList>
      <TabsPanel value="upcoming" keepMounted className={panel}>
        {upcoming}
      </TabsPanel>
      <TabsPanel value="check-ins" keepMounted className={panel}>
        {checkIns}
      </TabsPanel>
      <TabsPanel value="leaderboard" keepMounted className={panel}>
        {leaderboard}
      </TabsPanel>
    </Tabs>
  );
}
