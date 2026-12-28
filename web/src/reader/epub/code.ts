const listing =
  'pre,:is(p,div,section,figure,blockquote):is([data-type="programlisting"],[data-type="screen"],.programlisting,.sourceCode,.code-block,.codeblock,.terminal,.console,.code)';

function isListing(node: HTMLElement) {
  if (!node.textContent?.trim() || node.parentElement?.closest("pre")) return false;
  if (node.matches(listing)) return true;
  if (node.querySelector("p,div,pre,blockquote,ol,ul,table,section,figure")) return false;
  const code = node.querySelector(":scope > :is(code,kbd,samp)");
  if (code?.textContent?.trim() === node.textContent.trim()) return true;
  const style = getComputedStyle(node);
  return /\bmonospace\b/i.test(style.fontFamily) && /^(pre|break-spaces)/.test(style.whiteSpace);
}

export function codeBlocks(flow: HTMLElement) {
  const candidates = Array.from(flow.querySelectorAll<HTMLElement>(`${listing},p,div:not(.book-body)`));
  const blocks = new Set(candidates.filter(isListing));
  const wrappers = new Set<Element>();
  for (const block of blocks)
    for (let parent = block.parentElement; parent && parent !== flow; parent = parent.parentElement)
      if (blocks.has(parent)) wrappers.add(parent);
  return candidates.filter((node) => blocks.has(node) && !wrappers.has(node));
}
