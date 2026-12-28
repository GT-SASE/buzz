import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { MemberService } from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { NotificationService } from "../../packages/contract/src/gen/buzz/v1/notification_pb";
import { renderWithRpc } from "../helpers/rpc";

import { NotificationSettings } from "../../sites/web/src/app/portal/(member)/settings/notification-settings";
import { ProfileSettings } from "../../sites/web/src/app/portal/(member)/settings/profile-settings";

afterEach(cleanup);

describe("settings sections", () => {
  it("names each save button after its section", async () => {
    renderWithRpc(
      <>
        <NotificationSettings />
        <ProfileSettings />
      </>,
      (router) => {
        router.service(NotificationService, {
          mine: () => ({ eventEmails: true, electionEmails: true }),
        });
        router.service(MemberService, {
          profile: () => ({ graduationYear: 2028 }),
        });
      },
    );

    expect(
      await screen.findByRole("button", { name: "Save email settings" }),
    ).toBeTruthy();
    expect(
      await screen.findByRole("button", { name: "Save about you" }),
    ).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
  });

  it("shows a saved year, and an empty field for none", async () => {
    renderWithRpc(<ProfileSettings />, (router) => {
      router.service(MemberService, { profile: () => ({}) });
    });

    const input = (await screen.findByLabelText(
      "Graduation year",
    )) as HTMLInputElement;
    expect(input.value).toBe("");
    expect(input.getAttribute("aria-describedby")).toBe("graduation-year-hint");
  });

  it("keeps a typed year when reading the profile again fails", async () => {
    let down = false;
    const { queryClient } = renderWithRpc(<ProfileSettings />, (router) => {
      router.service(MemberService, {
        profile: () => {
          if (down) throw new ConnectError("Down.", Code.Unavailable);
          return { graduationYear: 2028 };
        },
      });
    });
    const input =
      await screen.findByLabelText<HTMLInputElement>("Graduation year");
    fireEvent.change(input, { target: { value: "2029" } });

    down = true;
    await act(() => queryClient.invalidateQueries());
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(screen.queryByRole("alert")).toBeNull();
    expect(
      screen.getByLabelText<HTMLInputElement>("Graduation year").value,
    ).toBe("2029");
  });
});
