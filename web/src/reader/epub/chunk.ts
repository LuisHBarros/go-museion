// A page shows a small part of its chapter, but the browser lays out every block it is
// given. So a drawn page keeps only the blocks around it, and hides the others.
export type Block = { path: number[]; first: number; last: number; top: number; clean: boolean };

const wrapper = "div,section,article,main,aside,blockquote,header,footer";
const block = `${wrapper},p,h1,h2,h3,h4,h5,h6,ul,ol,dl,table,pre,figure,hr,address,nav`;

const blank = (node: Element) =>
  !node.textContent?.trim() && !node.querySelector("img") && !node.matches("hr,img");

// A listing is never cut: its copy button reads all of it, and hidden lines have no text.
function opens(node: Element) {
  return (
    node.matches(wrapper) &&
    !node.matches("[data-copy-block]") &&
    node.childElementCount > 0 &&
    Array.from(node.childNodes).every((child) =>
      child instanceof Element ? child.matches(block) || blank(child) : !child.textContent?.trim(),
    )
  );
}

// The blocks a chapter can be cut between, and the columns each one covers. A wrapper, such
// as a section, is opened as long as it holds only blocks. A block is clean if it begins a
// page: what comes before it cannot move it.
export function measureBlocks(flow: HTMLElement, width: number) {
  const found: Block[] = [];
  const column = (rect: DOMRect) => Math.max(0, Math.floor((rect.left + 0.5) / width));
  const visit = (node: Element, path: number[], begun: Element[]) => {
    Array.from(node.children).forEach((child, i) => {
      const here = [...path, i];
      if (opens(child)) {
        visit(child, here, [...begun, child]);
        return;
      }
      const rects = child.getClientRects();
      if (!rects.length || blank(child)) return;
      const first = column(rects[0]);
      const before = found.at(-1);
      let clean = !before || first > before.last;
      if (before && clean)
        // Wrappers that begin with this block would add their own space above it.
        clean = begun.every((node, level) => {
          if (before.path.slice(0, level + 1).join() === path.slice(0, level + 1).join()) return true;
          const style = getComputedStyle(node);
          return style.paddingTop === "0px" && style.borderTopWidth === "0px";
        });
      found.push({
        path: here,
        first,
        last: Math.max(first, before?.last ?? 0, column(rects[rects.length - 1])),
        top: rects[0].top,
        clean,
      });
    });
  };
  visit(flow, [], []);
  return found;
}

function hideSiblings(flow: HTMLElement, path: number[], after: boolean) {
  let node: Element = flow;
  for (const [level, index] of path.entries()) {
    const children = node.children as HTMLCollectionOf<HTMLElement>;
    for (let i = after ? index + 1 : 0; i < (after ? children.length : index); i++)
      children[i].style.display = "none";
    const next = children[index];
    if (!after) {
      next.style.marginTop = "0";
      if (level < path.length - 1) next.style.paddingTop = next.style.borderTopWidth = "0";
    }
    node = next;
  }
  return node as HTMLElement;
}

// Hides in a copy of the chapter what the page does not need. Gives the column at which
// what is left begins.
export function hideOutside(flow: HTMLElement, blocks: Block[], page: number) {
  const start = blocks.findLastIndex((b) => b.clean && b.first <= page);
  // A few blocks more than the page shows, because what follows can move its end: the space
  // after a wrapper, or a heading that stays with its text.
  const end = blocks.findLastIndex((b) => b.first <= page) + 4;
  if (end < blocks.length - 1) hideSiblings(flow, blocks[end].path, true);
  if (start <= 0) return 0;
  hideSiblings(flow, blocks[start].path, false).style.marginTop = `${blocks[start].top}px`;
  return blocks[start].first;
}
