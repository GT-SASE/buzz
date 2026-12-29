import { Code, ConnectError } from "@connectrpc/connect";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, describe, expect, it, mock } from "bun:test";

import {
  MemberService,
  type MemberServiceListRequest,
} from "../../packages/contract/src/gen/buzz/v1/member_pb";
import { Role } from "../../packages/contract/src/gen/buzz/v1/role_pb";
import { holdTimers } from "../helpers/held-timer";
import { renderWithRpc } from "../helpers/rpc";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: React.ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({
    title,
    children,
  }: {
    title: string;
    children?: React.ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      {children}
    </div>
  ),
}));

const { MembersTable } =
  await import("../../sites/web/src/app/portal/(member)/admin/members/members-table");

/** What the roster was asked for, in order. */
let asked: MemberServiceListRequest[] = [];

const renderRoster = () =>
  renderWithRpc(<MembersTable />, (router) => {
    router.service(MemberService, {
      list: (request) => {
        asked.push(request);
        // A search nobody matches, so the empty state offers "Clear the search".
        if (request.search === "zzz") return { total: 0, members: [] };
        return {
          total: 60,
          members: [
            {
              id: "m1",
              name: "Ada Lovelace",
              email: "ada@gatech.edu",
              role: Role.MEMBER,
            },
          ],
        };
      },
      graduationYears: () => ({ years: {} }),
    });
  });

afterEach(() => {
  cleanup();
  asked = [];
});

/** Longer than the search debounce, so anything it would send has been sent. */
const pause = () => new Promise((resolve) => setTimeout(resolve, 450));

const searchBox = () => screen.getByLabelText("Search members");

describe("the roster search", () => {
  it("sends one trimmed search after typing stops, from the first page", async () => {
    renderRoster();
    await screen.findAllByText("Ada Lovelace");
    expect(asked).toHaveLength(1);

    fireEvent.change(searchBox(), { target: { value: "a" } });
    fireEvent.change(searchBox(), { target: { value: "ad" } });
    fireEvent.change(searchBox(), { target: { value: "  ada " } });
    await waitFor(() =>
      expect(asked.at(-1)).toMatchObject({ search: "ada", offset: 0 }),
    );
    await pause();

    // The first load, then the settled search: nothing for "a" or "ad".
    expect(asked.map((request) => request.search)).toEqual([undefined, "ada"]);
  });

  it("keeps the page when a typed character is deleted again", async () => {
    renderRoster();
    await screen.findAllByText("Ada Lovelace");

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText(/Showing 26-26 of 60 members/);
    const before = asked.length;

    fireEvent.change(searchBox(), { target: { value: "x" } });
    fireEvent.change(searchBox(), { target: { value: "" } });
    await pause();

    expect(asked).toHaveLength(before);
    expect(screen.getByText(/Showing 26-26 of 60 members/)).toBeTruthy();
  });

  it("follows the box when a keystroke lands before the last search has rendered", async () => {
    const timers = holdTimers(250);
    try {
      renderRoster();
      await screen.findAllByText("Ada Lovelace");

      // "ada" settles and is sent, and the box is emptied before React has
      // committed that: the keystroke runs against the render that still has
      // no search.
      fireEvent.change(searchBox(), { target: { value: "ada" } });
      timers.fire();
      fireEvent.change(searchBox(), { target: { value: "" } });
      await waitFor(() =>
        expect(asked.at(-1)).toMatchObject({ search: "ada", offset: 0 }),
      );
      await screen.findByText(/Showing 1-1 of 60 members/);

      fireEvent.click(screen.getByRole("button", { name: "Next" }));
      await screen.findByText(/Showing 26-26 of 60 members/);

      // The box says nothing, so the roster must stop searching "ada" and go
      // back to the first page.
      timers.fire();
      await waitFor(() => expect(asked.at(-1)?.search ?? "").toBe(""));
      expect(asked.at(-1)).toMatchObject({ offset: 0 });
      expect((searchBox() as HTMLInputElement).value).toBe("");
      expect(await screen.findByText(/Showing 1-1 of 60 members/)).toBeTruthy();
    } finally {
      timers.release();
    }
  });

  it("goes back to the first page when the search really changes", async () => {
    renderRoster();
    await screen.findAllByText("Ada Lovelace");

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText(/Showing 26-26 of 60 members/);

    fireEvent.change(searchBox(), { target: { value: "ada" } });
    await waitFor(() =>
      expect(asked.at(-1)).toMatchObject({ search: "ada", offset: 0 }),
    );
    expect(await screen.findByText(/Showing 1-1 of 60 members/)).toBeTruthy();
  });

  it("drops a search still waiting when the search is cleared", async () => {
    renderRoster();
    await screen.findAllByText("Ada Lovelace");

    fireEvent.change(searchBox(), { target: { value: "zzz" } });
    await screen.findByText('No members match "zzz".');

    // A new search, then the clear before its pause is up.
    fireEvent.change(searchBox(), { target: { value: "ada" } });
    fireEvent.click(screen.getByText("Clear the search"));
    await pause();

    expect(asked.map((request) => request.search)).not.toContain("ada");
    expect((searchBox() as HTMLInputElement).value).toBe("");
    expect(screen.queryByText('No members match "zzz".')).toBeNull();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);
  });
});

describe("a roster read that fails", () => {
  it("keeps the rows of the same search, and shows none under a new one", async () => {
    let down = false;
    const { queryClient } = renderWithRpc(<MembersTable />, (router) => {
      router.service(MemberService, {
        list: () => {
          if (down) throw new ConnectError("Down.", Code.Unavailable);
          return {
            total: 1,
            members: [
              {
                id: "m1",
                name: "Ada Lovelace",
                email: "ada@gatech.edu",
                role: Role.MEMBER,
              },
            ],
          };
        },
        graduationYears: () => ({ years: {} }),
      });
    });
    await screen.findAllByText("Ada Lovelace");

    down = true;
    await act(() => queryClient.invalidateQueries());
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);
    expect(screen.getByText(/Showing 1-1 of 1 member/)).toBeTruthy();

    fireEvent.change(searchBox(), { target: { value: "bo" } });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("Ada Lovelace")).toBeNull();
    expect(screen.queryByText(/Showing/)).toBeNull();
  });
});
