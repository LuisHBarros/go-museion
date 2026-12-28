// Index the original XML siblings before sanitization. Even steps select elements,
// odd steps select the text between elements. Offsets count UTF-16 code units.
export function numberTree(root: Element, path: string) {
  let step = 0;
  for (const child of Array.from(root.childNodes)) {
    if (child.nodeType === 1) {
      step += 2;
      numberTree(child as Element, `${path}/${step}`);
    } else if (child.nodeType === 3 && child.textContent) {
      const span = root.ownerDocument.createElementNS("http://www.w3.org/1999/xhtml", "span");
      span.dataset.cfi = `${path}/${step + 1}`;
      child.replaceWith(span);
      span.append(child);
    }
  }
}
function endpoint(node: Node, offset: number) {
  const span = node.parentElement?.closest<HTMLElement>("[data-cfi]");
  if (!span?.dataset.cfi) return;
  const r = new Range();
  r.selectNodeContents(span);
  r.setEnd(node, offset);
  return `${span.dataset.cfi}:${r.toString().length}`;
}
export function toCfi(range: Range) {
  const a = endpoint(range.startContainer, range.startOffset);
  const b = endpoint(range.endContainer, range.endOffset);
  if (!a || a.split("!")[0] !== b?.split("!")[0]) return;
  if (!b) return;
  if (a === b) return `cfi:epubcfi(${a})`;
  const start = a.split("/"),
    end = b.split("/");
  let i = 1;
  while (i < start.length - 1 && start[i] === end[i]) i++;
  return (
    "cfi:epubcfi(" +
    start.slice(0, i).join("/") +
    ",/" +
    start.slice(i).join("/") +
    ",/" +
    end.slice(i).join("/") +
    ")"
  );
}
function point(step: string) {
  const m = /^(\/\d+\/\d+!(?:\/\d+)+)(?::(\d+))?$/.exec(step);
  if (m) return { path: m[1], offset: Number(m[2] || 0) };
}
function withoutAssertions(cfi: string) {
  const parts: string[] = [];
  let cursor = 0;
  while (cursor < cfi.length) {
    const open = cfi.indexOf("[", cursor);
    if (open === -1) break;
    const close = cfi.indexOf("]", open + 1);
    if (close === -1) break;
    parts.push(cfi.slice(cursor, open));
    cursor = close + 1;
  }
  parts.push(cfi.slice(cursor));
  return parts.join("");
}
export function parse(cfi: string) {
  const content = /^(?:cfi:)?epubcfi\(([^)]+)\)$/.exec(withoutAssertions(cfi))?.[1];
  if (!content) return;
  const [base, start, end, extra] = content.split(",");
  if (extra !== undefined || !!start !== !!end) return;
  const a = point(base + (start || "")),
    b = point(base + (end || ""));
  if (a && b) return [a, b] as const;
}
export function fromCfi(root: ParentNode, cfi: string) {
  const points = parse(cfi);
  if (!points) return;
  const range = new Range();
  for (const [index, p] of points.entries()) {
    const span = root.querySelector(`[data-cfi="${p.path}"]`);
    if (!span) return;
    const tree = document.createTreeWalker(span, NodeFilter.SHOW_TEXT);
    let node = tree.nextNode() as Text | null,
      offset = p.offset;
    while (node && node.length < offset) {
      offset -= node.length;
      node = tree.nextNode() as Text | null;
    }
    if (!node) return;
    if (index === 0) range.setStart(node, offset);
    else range.setEnd(node, offset);
  }
  return range;
}
// Which of two places in the same chapter comes first.
type Point = { path: string; offset: number };
export function compare(a: Point, b: Point) {
  const x = a.path.split("/"),
    y = b.path.split("/");
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = Number.parseInt(x[i], 10) - Number.parseInt(y[i], 10);
    if (d) return d;
  }
  return x.length - y.length || a.offset - b.offset;
}
