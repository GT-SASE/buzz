import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { act, cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  vi,
} from "bun:test";

import { AnnouncementService } from "../../packages/contract/src/gen/buzz/v1/announcement_pb";
import { renderWithRpc } from "../helpers/rpc";

const toast = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
mock.module("sonner", () => ({ toast }));
const revalidateAnnouncement = vi.fn(() => Promise.resolve());
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/announcement/revalidate-announcement",
  () => ({ revalidateAnnouncement }),
);

const { AnnouncementForm } =
  await import("../../sites/web/src/app/portal/(member)/admin/announcement/announcement-form");

beforeEach(() => {
  toast.success.mockClear();
  toast.error.mockClear();
  toast.warning.mockClear();
  revalidateAnnouncement.mockReset();
  revalidateAnnouncement.mockImplementation(() => Promise.resolve());
});
afterEach(cleanup);

describe("saving the banner", () => {
  it("says it is live and only warns when the cache action throws, never an error", async () => {
    const user = userEvent.setup();
    revalidateAnnouncement.mockRejectedValueOnce(
      new Error("server action failed"),
    );
    renderWithRpc(<AnnouncementForm />, (router) =>
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message: "Old" }),
        set: () => ({ updatedAt: timestampFromDate(new Date()) }),
      }),
    );

    const message = await screen.findByLabelText("Message");
    await user.clear(message);
    await user.type(message, "New");
    await user.click(screen.getByRole("button", { name: "Save banner" }));

    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        "The public site may take a moment to show the banner.",
      ),
    );
    expect(toast.success).toHaveBeenCalledWith("Banner is live.");
    expect(toast.error).not.toHaveBeenCalled();
  });
});

describe("a banner saved by someone else", () => {
  it("leaves the typed message alone and says so", async () => {
    const user = userEvent.setup();
    let message = "Old";
    const { queryClient } = renderWithRpc(<AnnouncementForm />, (router) =>
      router.service(AnnouncementService, {
        get: () => ({ enabled: true, message }),
      }),
    );
    const field = await screen.findByLabelText<HTMLTextAreaElement>("Message");
    await user.type(field, " news");

    message = "Theirs";
    await act(() => queryClient.invalidateQueries());

    expect(
      await screen.findByText(/Someone else saved the banner\./),
    ).toBeTruthy();
    expect(field.value).toBe("Old news");
  });
});
