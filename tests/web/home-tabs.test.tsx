import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "bun:test";

import { HomeTabs } from "../../sites/web/src/app/portal/(member)/home-tabs";

afterEach(cleanup);

const tabs = () =>
  render(
    <HomeTabs
      upcoming={<p>Next up</p>}
      checkIns={<p>Past ones</p>}
      leaderboard={<p>Standings</p>}
    />,
  );
const selected = () => screen.getByRole("tab", { selected: true }).textContent;
/** Hidden panels are out of the accessibility tree, so this finds one. */
const shown = () => screen.getByRole("tabpanel").textContent;

describe("HomeTabs", () => {
  it("shows one list at a time, Upcoming first", async () => {
    const user = userEvent.setup();
    tabs();

    expect(screen.getByRole("tablist", { name: "Activity" })).toBeTruthy();
    expect(selected()).toBe("Upcoming");
    expect(shown()).toBe("Next up");

    await user.click(screen.getByRole("tab", { name: "Check-ins" }));
    expect(shown()).toBe("Past ones");
  });

  it("moves with the arrow keys and takes one tab stop", async () => {
    const user = userEvent.setup();
    tabs();

    await user.tab();
    expect(document.activeElement?.textContent).toBe("Upcoming");

    await user.keyboard("{ArrowRight}");
    expect(document.activeElement?.textContent).toBe("Check-ins");
    expect(selected()).toBe("Check-ins");
    expect(shown()).toBe("Past ones");

    // Past the first one, the arrows come round to the last.
    await user.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(selected()).toBe("Leaderboard");
    expect(screen.getAllByRole("tab").map((tab) => tab.tabIndex)).toEqual([
      -1, -1, 0,
    ]);
  });
});
