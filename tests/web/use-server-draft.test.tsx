import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "bun:test";

import { useServerDraft } from "../../sites/web/src/app/portal/_lib/use-server-draft";

const trim = (text: string) => text.trim();

const mount = () =>
  renderHook(
    ({ latest, saving }) => useServerDraft<string>(latest, saving, trim),
    { initialProps: { latest: "old", saving: false } },
  );

type Page = { title: string; body: string };

/** As the page editor: Go trims the title and keeps the body as sent. */
const trimTitle = (page: Page) => ({ ...page, title: page.title.trim() });
const old: Page = { title: "Title", body: "old" };

const mountPage = () =>
  renderHook(({ latest }) => useServerDraft<Page>(latest, false, trimTitle), {
    initialProps: { latest: old },
  });

describe("useServerDraft", () => {
  it("does not take its own trimmed save for someone else's", () => {
    const { result, rerender } = mount();
    act(() => result.current.setDraft("mine "));
    act(() => result.current.markSaved("mine "));
    act(() => result.current.setDraft("mine and more"));
    rerender({ latest: "mine", saving: false });

    expect(result.current.changed).toBe(false);
    expect(result.current.dirty).toBe(true);
    expect(result.current.draft).toBe("mine and more");

    act(() => result.current.setDraft("mine"));
    expect(result.current.dirty).toBe(false);
  });

  it("settles on a save whose answer was lost", () => {
    const { result, rerender } = mount();
    act(() => result.current.setDraft("mine "));
    rerender({ latest: "mine", saving: false });

    expect(result.current.changed).toBe(false);
    expect(result.current.dirty).toBe(false);
  });

  it("reports another officer's save that was read during one that failed", () => {
    const { result, rerender } = mount();
    act(() => result.current.setDraft("mine"));
    rerender({ latest: "theirs", saving: true });
    expect(result.current.changed).toBe(false);
    rerender({ latest: "theirs", saving: false });

    expect(result.current.changed).toBe(true);
    expect(result.current.draft).toBe("mine");
  });

  it("counts a space at the end as an edit", () => {
    const { result } = mount();
    act(() => result.current.setDraft("old "));
    expect(result.current.dirty).toBe(true);
  });

  it("does not swap the text under an upload that started on a clean form", () => {
    const { result, rerender } = mount();
    rerender({ latest: "theirs", saving: true });
    expect(result.current.draft).toBe("old");
    act(() => result.current.setDraft("old image"));
    rerender({ latest: "theirs", saving: false });

    expect(result.current.changed).toBe(true);
    expect(result.current.draft).toBe("old image");
  });

  it("keeps the notice when someone else brings back a text sent from here", () => {
    const { result, rerender } = mount();
    act(() => result.current.markSent("mine"));
    act(() => result.current.setDraft("mine and more"));
    rerender({ latest: "theirs", saving: false });
    rerender({ latest: "mine", saving: false });

    expect(result.current.changed).toBe(true);
  });

  it("knows its own save when the answer was lost and more was typed", () => {
    const { result, rerender } = mount();
    act(() => result.current.setDraft("mine"));
    act(() => result.current.markSent("mine"));
    act(() => result.current.setDraft("mine and more"));
    // Sent again, and refused, before the saved text was read.
    act(() => result.current.markSent("mine and more"));
    rerender({ latest: "mine", saving: false });

    expect(result.current.changed).toBe(false);
    expect(result.current.draft).toBe("mine and more");
    expect(result.current.dirty).toBe(true);
  });

  it("reports another officer's text that differs only in end spaces", () => {
    const { result, rerender } = mountPage();
    act(() => result.current.setDraft({ title: "Title", body: "mine" }));
    rerender({ latest: { title: "Title", body: "mine\n" } });

    expect(result.current.changed).toBe(true);
    expect(result.current.dirty).toBe(true);
  });

  it("does not mark an end space in the body saved", () => {
    const { result, rerender } = mountPage();
    act(() => result.current.markSent({ title: "Title", body: "mine" }));
    act(() => result.current.setDraft({ title: "Title", body: "mine " }));
    rerender({ latest: { title: "Title", body: "mine" } });

    expect(result.current.changed).toBe(false);
    expect(result.current.dirty).toBe(true);
  });

  it("settles a form whose title came back trimmed", () => {
    const { result, rerender } = mountPage();
    const sent = { title: "New ", body: "old" };
    act(() => result.current.setDraft(sent));
    act(() => result.current.markSaved(sent));
    rerender({ latest: { title: "New", body: "old" } });

    expect(result.current.dirty).toBe(false);
    expect(result.current.changed).toBe(false);
  });
});
