import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "bun:test";

import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { renderWithRpc } from "../helpers/rpc";

import { SoftButton } from "../../sites/web/src/app/portal/_components/controls";
import { ConfirmDialog } from "../../sites/web/src/app/portal/_components/confirm-dialog";
import { ProfileSettings } from "../../sites/web/src/app/portal/(member)/settings/profile-settings";

afterEach(cleanup);

/**
 * A disabled button that has focus drops it to <body> and does not get it back.
 * The member-facing save buttons are held with `aria-disabled` instead, so a
 * keyboard or screen-reader member stays where they pressed.
 */
describe("a save button that is waiting on the server", () => {
  /** The profile service, with the save held in flight until `release()`. */
  function profileOnGo() {
    let year: number | undefined = 2028;
    const saved: (number | undefined)[] = [];
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => (release = resolve));
    return {
      saved,
      release: () => release(),
      routes: (router: Parameters<Parameters<typeof renderWithRpc>[1]>[0]) =>
        router.service(MemberService, {
          profile: () => ({ graduationYear: year }),
          setProfile: async (request) => {
            saved.push(request.graduationYear);
            await gate;
            year = request.graduationYear;
            return { graduationYear: year };
          },
        }),
    };
  }

  it("keeps focus while saving, sends one request however often it is pressed, and still has focus when done", async () => {
    const go = profileOnGo();
    renderWithRpc(<ProfileSettings />, go.routes);
    const user = userEvent.setup();

    const input = (await screen.findByLabelText(
      "Graduation year",
    )) as HTMLInputElement;
    await user.clear(input);
    await user.type(input, "2029");
    const save = screen.getByRole("button", { name: "Save about you" });
    expect(save.getAttribute("aria-disabled")).toBeNull();

    save.focus();
    await user.keyboard("{Enter}");
    await waitFor(() =>
      expect(save.getAttribute("aria-disabled")).toBe("true"),
    );
    expect(save.textContent).toBe("Saving...");
    expect(document.activeElement).toBe(save);

    // Another press, a click, and Enter in the field itself: all ignored.
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    await user.click(save);
    input.focus();
    await user.keyboard("{Enter}");
    expect(go.saved).toEqual([2029]);

    save.focus();
    go.release();
    await waitFor(() => expect(save.textContent).toBe("Save about you"));
    // Saved, so there is nothing left to save: held again, and still focused.
    await waitFor(() =>
      expect(save.getAttribute("aria-disabled")).toBe("true"),
    );
    expect(document.activeElement).toBe(save);
    expect(go.saved).toEqual([2029]);
  });

  it("does not send an unchanged year", async () => {
    const go = profileOnGo();
    renderWithRpc(<ProfileSettings />, go.routes);
    const user = userEvent.setup();
    const save = await screen.findByRole("button", { name: "Save about you" });
    expect(save.getAttribute("aria-disabled")).toBe("true");
    // Nothing to save, so it is not drawn unless it has focus.
    expect(save.classList.contains("not-focus:invisible")).toBe(true);
    await user.click(save);
    save.focus();
    await user.keyboard("{Enter}");
    expect(go.saved).toEqual([]);

    await user.type(screen.getByLabelText("Graduation year"), "{Backspace}9");
    expect(save.classList.contains("not-focus:invisible")).toBe(false);
  });

  it("stays drawn after a save that failed, with the change still to send", async () => {
    let tries = 0;
    renderWithRpc(<ProfileSettings />, (router) =>
      router.service(MemberService, {
        profile: () => ({ graduationYear: 2028 }),
        setProfile: () => {
          tries++;
          throw new Error("no");
        },
      }),
    );
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Graduation year");
    await user.clear(input);
    await user.type(input, "2029");
    const save = screen.getByRole("button", { name: "Save about you" });
    await user.click(save);

    await waitFor(() => expect(tries).toBe(1));
    await waitFor(() => expect(save.textContent).toBe("Save about you"));
    expect(save.classList.contains("not-focus:invisible")).toBe(false);
    expect(save.getAttribute("aria-disabled")).toBeNull();
  });
});

describe("SoftButton", () => {
  it("runs its click handler only while it is not held", async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    const view = render(<SoftButton onClick={onClick}>Go</SoftButton>);
    await user.click(screen.getByRole("button", { name: "Go" }));
    expect(onClick).toHaveBeenCalledTimes(1);

    view.rerender(
      <SoftButton disabled onClick={onClick}>
        Go
      </SoftButton>,
    );
    const held = screen.getByRole("button", { name: "Go" });
    expect(held.hasAttribute("disabled")).toBe(false);
    expect(held.getAttribute("aria-disabled")).toBe("true");
    held.focus();
    await user.keyboard("{Enter}");
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(document.activeElement).toBe(held);
  });

  it("does not open the dialog it triggers while it is held, and does once it is not", async () => {
    const user = userEvent.setup();
    const view = render(
      <ConfirmDialog
        title="Withdraw?"
        body="Sure?"
        action="Withdraw"
        onConfirm={() => undefined}
      >
        <SoftButton disabled>Withdraw</SoftButton>
      </ConfirmDialog>,
    );
    await user.click(screen.getByRole("button", { name: "Withdraw" }));
    expect(screen.queryByRole("alertdialog")).toBeNull();

    view.rerender(
      <ConfirmDialog
        title="Withdraw?"
        body="Sure?"
        action="Withdraw"
        onConfirm={() => undefined}
      >
        <SoftButton>Withdraw</SoftButton>
      </ConfirmDialog>,
    );
    await user.click(screen.getByRole("button", { name: "Withdraw" }));
    expect(await screen.findByRole("alertdialog")).toBeTruthy();
  });
});
