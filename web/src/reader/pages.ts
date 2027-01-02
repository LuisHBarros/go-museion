import type { Schema } from "../api/client";
export type Notify = (text: string) => void;
export type Size = { w: number; h: number };
export type Mark = Pick<Schema["Bookmark"], "locator" | "percent" | "note"> & { id?: number; quote?: string };
export type Contents = { name: string; page: number; depth: number; stop?: number }[];
export interface Pages {
  count: number;
  // False while the number of a page can still change.
  counted?: boolean;
  text?: boolean;
  contents?: Contents;
  loadContents?(): Promise<Contents>;
  layout(size: Size, font: string, anchor: string, publisher?: { family: boolean; paper: string }): void;
  ratio(n: number): number;
  page(n: number, size: Size, marks: Mark[]): HTMLElement;
  // Draws what is in the window again, as sharp as the screen, after a zoom or a move.
  sharpen?(root: HTMLElement): void;
  // A drawing of one picture of the page, for the picture viewer.
  picture?(place: HTMLElement): Promise<string>;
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
// Only user-activated web links may leave the reader.
export function webLink(link: HTMLAnchorElement, href: string) {
  if (!/^https?:\/\//i.test(href) || !URL.canParse(href)) return false;
  link.href = href;
  link.target = "_blank";
  link.rel = "noopener noreferrer";
  return true;
}

export function numbered(count: number, first: number) {
  return {
    count,
    layout() {},
    locate: (n: number) => `page:${n + first}`,
    find: (locator: string) =>
      Math.min(count - 1, Math.max(0, Number(/^page:(\d+)$/.exec(locator)?.[1] || 0) - first)),
    percent: (n: number) => (n + 1) / count,
  };
}

export function element<T extends Element = HTMLElement>(root: ParentNode, selector: string) {
  const result = root.querySelector<T>(selector);
  if (!result) throw new Error(`Reader control missing: ${selector}`);
  return result;
}
