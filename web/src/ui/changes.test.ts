import { expect, it, vi } from "vitest";
import { Edits } from "./changes";

it("replays later edits when the first save fails", async () => {
  const publish = vi.fn(),
    failed = vi.fn(),
    edits = new Edits<string[]>([], publish);
  const first = edits.push(
    (v) => [...v, "one"],
    async () => {
      throw new Error("offline");
    },
    failed,
  );
  const second = edits.push(
    (v) => [...v, "two"],
    async (data) => {
      expect(data).toEqual(["two"]);
    },
    failed,
  );
  expect(publish).toHaveBeenLastCalledWith(["one", "two"]);
  await Promise.all([first, second]);
  expect(failed).toHaveBeenCalledTimes(1);
  expect(publish).toHaveBeenLastCalledWith(["two"]);
});
