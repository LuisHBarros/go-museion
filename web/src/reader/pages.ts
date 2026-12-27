import type { Schema } from "../api/client";
export type Size = { w: number; h: number };
export type Mark = Pick<Schema["Bookmark"], "locator" | "percent" | "note"> & { id?: number; quote?: string };
export interface Pages {
  count: number;
  text?: boolean;
  contents?: { name: string; locator: string }[];
  layout(size: Size, font: string, anchor: string): void;
  ratio(n: number): number;
  page(n: number, size: Size, marks: Mark[], zoom: number): HTMLElement;
  preview?(indices: number[], nearby: number[], bounds: Size): void;
  select?(range: Range): string | undefined;
  locate(n: number): string;
  find(locator: string): number;
  percent(n: number): number;
  close(): void;
}
export function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", ...children: (Node | string)[]) {
  const box = document.createElement(tag);
  box.className = cls;
  box.append(...children);
  return box;
}
export function numbered(count: number, first: number) {
  return {
    count,
    layout() {},
    locate: (n: number) => `page:${n + first}`,
    find: (locator: string) =>
      Math.min(count - 1, Math.max(0, Number(locator.match(/^page:(\d+)$/)?.[1] || 0) - first)),
    percent: (n: number) => (n + 1) / count,
  };
}

export function element<T extends Element = HTMLElement>(root: ParentNode, selector: string) {
  const result = root.querySelector<T>(selector);
  if (!result) throw new Error(`Reader control missing: ${selector}`);
  return result;
}
