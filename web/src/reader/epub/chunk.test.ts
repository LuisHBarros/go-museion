// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { type Block, hideOutside } from "./chunk";

// Ten paragraphs in two sections, two on each page.
function chapter() {
  const flow = document.createElement("div");
  const texts = Array.from({ length: 10 }, (_, i) => `<p>${i}</p>`);
  flow.innerHTML = `<section>${texts.slice(0, 5).join("")}</section><section>${texts.slice(5).join("")}</section>`;
  const blocks: Block[] = texts.map((_, i) => ({
    path: [Math.floor(i / 5), i % 5],
    first: Math.floor(i / 2),
    last: Math.floor(i / 2),
    top: i % 2 ? 40 : 7,
    clean: i % 2 === 0,
  }));
  return { flow, blocks };
}
const left = (flow: HTMLElement) =>
  Array.from(flow.querySelectorAll("p"))
    .filter((p) => !p.closest('[style*="display: none"]'))
    .map((p) => Number(p.textContent));

describe("a drawn page", () => {
  it("keeps what follows the first page of a chapter", () => {
    const { flow, blocks } = chapter();
    expect(hideOutside(flow, blocks, 0)).toBe(0);
    expect(left(flow)).toEqual([0, 1, 2, 3, 4, 5]);
  });
  it("begins with the last block that begins a page, where that block was", () => {
    const { flow, blocks } = chapter();
    expect(hideOutside(flow, blocks, 3)).toBe(3);
    expect(left(flow)).toEqual([6, 7, 8, 9]);
    expect(flow.querySelectorAll("p")[6].style.marginTop).toBe("7px");
    expect(flow.querySelectorAll("p")).toHaveLength(10);
  });
  it("goes back to an earlier page if a block runs on from there", () => {
    const { flow, blocks } = chapter();
    blocks[6].clean = false;
    expect(hideOutside(flow, blocks, 3)).toBe(2);
    expect(left(flow)).toEqual([4, 5, 6, 7, 8, 9]);
  });
  it("keeps all of a chapter that has nowhere to be cut", () => {
    const { flow } = chapter();
    expect(hideOutside(flow, [], 3)).toBe(0);
    expect(left(flow)).toHaveLength(10);
  });
});
