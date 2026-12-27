import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "bun:test";

import { useServerDraft } from "../../sites/web/src/app/portal/_lib/use-server-draft";

const mount = () =>
  renderHook(({ latest, saving }) => useServerDraft<string>(latest, saving), {
    initialProps: { latest: "old", saving: false },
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
});
