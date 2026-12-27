import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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

import { EventService } from "../../packages/contract/src/gen/buzz/v1/event_pb";
import { rpcWrapper } from "../helpers/rpc";

const toastSuccess = vi.fn();
mock.module("sonner", () => ({
  toast: {
    success: (message: unknown) => toastSuccess(message),
    error: vi.fn(),
  },
}));

const { HomeFeedback } = await import("~/app/portal/(member)/home-feedback");

let pending: { id: string; title: string }[];
const submitted = vi.fn();
let rpc: ReturnType<typeof rpcWrapper>;

beforeEach(() => {
  toastSuccess.mockReset();
  submitted.mockReset();
  pending = [{ id: "e1", title: "GBM 4" }];
  rpc = rpcWrapper(({ service }) => {
    service(EventService, {
      pendingFeedback: () => ({ events: pending }),
      submitFeedback: (request) => {
        submitted(request);
        pending = pending.slice(1);
        return {};
      },
    });
  });
});
afterEach(cleanup);

const mount = () =>
  render(
    <main id="content" tabIndex={-1}>
      <HomeFeedback />
    </main>,
    { wrapper: rpc.wrapper },
  );
const send = () => screen.getByRole("button", { name: "Send" });

describe("the home's feedback card", () => {
  it("sends the rating and comment, then goes away", async () => {
    const user = userEvent.setup();
    mount();

    expect(await screen.findByText("GBM 4")).toBeTruthy();
    expect(screen.getAllByRole("radio")).toHaveLength(5);
    expect(screen.getByText("Officers see no names")).toBeTruthy();
    expect(send().getAttribute("aria-disabled")).toBe("true");
    await user.click(screen.getByRole("radio", { name: "4" }));
    await user.type(screen.getByLabelText("Comment (optional)"), "Loved it");
    await user.click(send());

    await waitFor(() => expect(screen.queryByText("GBM 4")).toBeNull());
    expect(document.activeElement?.id).toBe("content");
    expect(submitted.mock.calls[0]?.[0]).toMatchObject({
      eventId: "e1",
      rating: 4,
      comment: "Loved it",
    });
    expect(toastSuccess).toHaveBeenCalledWith("Feedback sent.");
  });

  it("offers the next event with an empty form", async () => {
    pending = [
      { id: "e2", title: "GBM 5" },
      { id: "e1", title: "GBM 4" },
    ];
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("radio", { name: "2" }));
    await user.click(send());

    expect(await screen.findByText("GBM 4")).toBeTruthy();
    expect(screen.queryByText("GBM 5")).toBeNull();
    expect(
      screen.getByRole<HTMLInputElement>("radio", { name: "2" }).checked,
    ).toBe(false);
  });

  it("sends nothing until a rating is picked", async () => {
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "Send" }));

    expect(submitted).not.toHaveBeenCalled();
  });

  it("is not there when nothing awaits feedback", async () => {
    pending = [];
    const { container } = mount();

    await waitFor(() => expect(rpc.queryClient.isFetching()).toBe(0));
    expect(container.textContent).toBe("");
  });

  it("keeps the card and says why when the answer is refused", async () => {
    rpc = rpcWrapper(({ service }) => {
      service(EventService, {
        pendingFeedback: () => ({ events: pending }),
        submitFeedback: () => {
          throw new ConnectError(
            "Feedback is closed for this event.",
            Code.InvalidArgument,
          );
        },
      });
    });
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("radio", { name: "5" }));
    await user.click(send());

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Feedback is closed for this event.",
    );
    expect(screen.getByText("GBM 4")).toBeTruthy();
  });
});
