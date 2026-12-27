// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../api/client";
import { notes, progress } from "./marks";
import { type Mark, numbered, type Pages } from "./pages";

vi.mock("../api/client", () => ({ api: vi.fn(), queryClient: { invalidateQueries: vi.fn() } }));

afterEach(() => {
  vi.useRealTimers();
  vi.resetAllMocks();
});

describe("saving a place", () => {
  it("coalesces moves, limits saves and flushes when the reader closes", async () => {
    vi.useFakeTimers();
    const ctrl = new AbortController();
    const save = progress("/book", vi.fn(), ctrl.signal);
    save.schedule("page:1", 0.1);
    await vi.advanceTimersByTimeAsync(1000);
    save.schedule("page:2", 0.2);
    await vi.advanceTimersByTimeAsync(1999);
    expect(api).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(api).toHaveBeenCalledWith("/book/progress", {
      method: "PUT",
      body: JSON.stringify({ locator: "page:2", percent: 0.2 }),
      keepalive: true,
    });
    save.schedule("page:3", 0.3);
    await vi.advanceTimersByTimeAsync(4999);
    expect(api).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(api).toHaveBeenCalledTimes(2);
    save.schedule("page:4", 0.4);
    ctrl.abort();
    await vi.advanceTimersByTimeAsync(0);
    expect(api).toHaveBeenCalledTimes(3);
  });
});

describe("bookmarks", () => {
  function mount(marks: Mark[]) {
    const ctrl = new AbortController();
    const root = document.createElement("main");
    root.innerHTML =
      '<button id="read-mark"></button><form id="read-note"><textarea></textarea><button class="drop"></button></form><button id="read-pick"></button>';
    const pages: Pages = {
      ...numbered(3, 0),
      ratio: () => 1,
      page: () => document.createElement("div"),
      close() {},
    };
    const notify = vi.fn();
    const { edit } = notes(
      root,
      "/book",
      () => pages,
      marks,
      () => 0,
      () => [0],
      vi.fn(),
      notify,
      ctrl.signal,
    );
    return {
      toggle: () => root.querySelector("button")?.click(),
      dispose: () => ctrl.abort(),
      edit,
      root,
      notify,
    };
  }
  const original = { id: 7, note: "", locator: "page:0", percent: 1 / 3 };
  it("rolls back failed edits and removals", async () => {
    const marks: Mark[] = [original];
    const { toggle, edit, root, dispose, notify } = mount(marks);
    vi.mocked(api).mockRejectedValue(new Error("Offline"));
    toggle();
    expect(marks).toEqual([]);
    await vi.waitFor(() => expect(marks).toEqual([original]));
    edit(original);
    const field = root.querySelector("textarea");
    if (field) field.value = "New note";
    root.querySelector("form")?.dispatchEvent(new SubmitEvent("submit", { cancelable: true }));
    expect(marks[0].note).toBe("New note");
    await vi.waitFor(() => expect(marks).toEqual([original]));
    expect(notify).toHaveBeenCalledTimes(2);
    dispose();
  });
  it("waits for a pending create before deleting, undoing only the failed removal", async () => {
    const marks: Mark[] = [];
    const { toggle, dispose } = mount(marks);
    vi.mocked(api).mockResolvedValueOnce(original).mockRejectedValueOnce(new Error("Offline"));
    toggle();
    expect(marks).toHaveLength(1);
    toggle();
    expect(marks).toEqual([]);
    await vi.waitFor(() => expect(marks).toEqual([original]));
    expect(api).toHaveBeenLastCalledWith("/book/bookmarks/7", { method: "DELETE", body: undefined });
    dispose();
  });
});
