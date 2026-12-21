import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, mock } from "bun:test";

import { HeadshotService } from "../../packages/contract/src/gen/buzz/v1/headshot_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({
  toast: { success: () => undefined, error: () => undefined },
}));

mock.module(
  "../../sites/web/src/app/portal/(member)/settings/refresh-board",
  () => ({ refreshBoard: () => Promise.resolve() }),
);

const { HeadshotSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/headshot-settings");

afterEach(cleanup);

describe("board photo settings", () => {
  it("stays hidden for a member who holds no board seat", async () => {
    renderWithRpc(<HeadshotSettings name="Ada" />, (router) => {
      router.service(HeadshotService, { mine: () => ({ roles: [] }) });
    });

    expect(await screen.findByText("Loading board photo.")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Loading board photo.")).toBeNull(),
    );
    expect(screen.queryByRole("heading", { name: "Board photo." })).toBeNull();
  });

  it("says why the photo section could not load", async () => {
    renderWithRpc(<HeadshotSettings name="Ada" />, (router) => {
      router.service(HeadshotService, {
        mine: () => {
          throw new ConnectError("Photo settings are down.", Code.Unavailable);
        },
      });
    });

    expect(await screen.findByText("Photo settings are down.")).toBeTruthy();
  });

  it("shows the upload controls to a sitting officer", async () => {
    renderWithRpc(<HeadshotSettings name="Ada" />, (router) => {
      router.service(HeadshotService, {
        mine: () => ({ roles: ["President"] }),
      });
    });

    expect(
      await screen.findByRole("heading", { name: "Board photo." }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Upload photo" })).toBeTruthy();
  });
});
