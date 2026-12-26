import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "bun:test";

import { MoreActions } from "../../sites/web/src/app/portal/_components/more-actions";

afterEach(cleanup);

const menu = () =>
  render(
    <>
      <MoreActions
        label="More for GBM"
        primary={<button type="button">Attendance</button>}
      >
        <button type="button">Edit</button>
      </MoreActions>
      <button type="button">Elsewhere</button>
    </>,
  );
const more = () => screen.getByRole("button", { name: "More for GBM" });
const edit = () => screen.queryByRole("button", { name: "Edit" });

describe("MoreActions", () => {
  it("opens and shuts from its own button", async () => {
    const user = userEvent.setup();
    menu();
    expect(edit()).toBeNull();
    expect(more().getAttribute("aria-expanded")).toBe("false");

    await user.click(more());
    expect(more().getAttribute("aria-expanded")).toBe("true");
    expect(edit()).toBeTruthy();

    await user.click(more());
    expect(edit()).toBeNull();
  });

  it("shuts on Escape and puts focus back on its button", async () => {
    const user = userEvent.setup();
    menu();
    await user.click(more());
    await user.tab();
    expect(document.activeElement).toBe(edit());

    await user.keyboard("{Escape}");
    expect(edit()).toBeNull();
    expect(document.activeElement).toBe(more());
  });

  it("shuts when focus leaves it", async () => {
    const user = userEvent.setup();
    menu();
    await user.click(more());
    await user.tab();
    await user.tab();

    expect(document.activeElement?.textContent).toBe("Elsewhere");
    expect(edit()).toBeNull();
  });
});
