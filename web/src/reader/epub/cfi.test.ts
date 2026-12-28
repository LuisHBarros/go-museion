// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { compare, fromCfi, toCfi } from "./cfi";
import { clean, xml } from "./clean";

function sample() {
  const page = xml(
    `<html xmlns="http://www.w3.org/1999/xhtml"><head/><body><script>alert(1)</script><p onclick="bad()">One <i>two</i> three.</p><img onerror="bad()" src="https://example.org/"/><a href="javascript:alert()">away</a><iframe src="/auth"/><form/><img src="cover.jpg"/></body></html>`,
  );
  return clean(page, "/6/14", (path) => (path === "cover.jpg" ? "blob:inside" : undefined));
}
describe("EPUB locations", () => {
  it("keeps the original steps after removing unsafe markup", () => {
    const root = sample();
    expect(root.querySelector("script,form,iframe,[onclick],[onerror],[href]")).toBeNull();
    expect(root.querySelectorAll("img")).toHaveLength(1);
    expect(root.querySelector("img")?.getAttribute("src")).toBe("blob:inside");
    expect(root.querySelector("span")?.dataset.cfi).toBe("/6/14!/4/4/1");
  });
  for (const [locator, text] of [
    ["cfi:epubcfi(/6/14!/4/4/1:2)", ""],
    ["cfi:epubcfi(/6/14!/4/4,/1:1,/2/1:3)", "ne two"],
    ["cfi:epubcfi(/6/14!/4/4/2,/1:0,/1:3)", "two"],
    ["cfi:epubcfi(/6/14!/4/4,/1:1,/3:2)", "ne two t"],
  ]) {
    it(`round trips ${locator}`, () => {
      const range = fromCfi(sample(), locator);
      expect(range?.toString()).toBe(text);
      if (range) expect(toCfi(range)).toEqual(locator);
    });
  }
  it("puts places in reading order", () => {
    const places = [
      { path: "/6/14!/4/2/1", offset: 9 },
      { path: "/6/14!/4/4/1", offset: 2 },
      { path: "/6/14!/4/4/1", offset: 10 },
      { path: "/6/14!/4/4/2/1", offset: 0 },
      { path: "/6/14!/4/4/3", offset: 0 },
      { path: "/6/14!/4/10/1", offset: 0 },
    ];
    expect(places.toReversed().sort(compare)).toEqual(places);
    expect(compare(places[1], { ...places[1] })).toBe(0);
  });
  it("rejects missing nodes, offsets and malformed inputs", () => {
    for (const bad of ["cfi:epubcfi(/6/14!/4/4/1:123)", "bad", "cfi:epubcfi(/6/12!/4/4/1:2)"])
      expect(fromCfi(sample(), bad)).toBeUndefined();
  });
});
