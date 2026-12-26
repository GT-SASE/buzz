import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { MemberCard } from "../../sites/web/src/app/portal/_components/member-card";

afterEach(cleanup);

const card = (tierPoints: number) =>
  render(
    <MemberCard
      name="Ada"
      memberSince="Sep 2025"
      totalPoints={10}
      totalEvents={2}
      tierPoints={tierPoints}
      term="Fall 2026"
    />,
  );

describe("MemberCard", () => {
  it("shows the semester's points beside an all-time tier", () => {
    const { container } = card(35);

    expect(container.textContent).toContain("10 points");
    expect(screen.getByText("2 events, Fall 2026")).toBeTruthy();
    expect(screen.getByText("Since Sep 2025")).toBeTruthy();
    expect(screen.getByText("Regular")).toBeTruthy();
    // A rank is a place on the leaderboard, which this is not.
    expect(container.textContent).not.toContain("Rank");
    expect(screen.getByText("15 to Active")).toBeTruthy();
  });

  it("has no next tier to count down to at the top one", () => {
    const { container } = card(230);

    expect(screen.getByText("Distinguished")).toBeTruthy();
    expect(container.textContent).not.toContain(" to ");
  });
});
