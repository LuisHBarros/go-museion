import purify from "dompurify";
import { tr } from "../../i18n";
import { numberTree } from "./cfi";

export function xml(data: string) {
  const doc = new DOMParser().parseFromString(data, "application/xml");
  if (doc.querySelector("parsererror")) throw new Error(tr("Invalid EPUB document."));
  return doc;
}
export function clean(doc: Document, spine: string, image: (path: string) => string | undefined) {
  const body = doc.querySelector("body");
  if (!body) throw new Error(tr("Chapter has no body."));
  const index = Array.from(body.parentElement?.children || []).indexOf(body);
  for (const node of body.querySelectorAll("*")) {
    if (node instanceof HTMLElement || node instanceof SVGElement) {
      delete node.dataset.cfi;
      delete node.dataset.ref;
      delete node.dataset.anchor;
    } else {
      // Generic XML elements do not expose dataset.
      for (const attribute of ["data-cfi", "data-ref", "data-anchor"]) node.removeAttribute(attribute);
    }
    const anchor = node.getAttribute("id") || node.getAttribute("name");
    if (anchor) node.setAttribute("data-anchor", anchor);
    const href = node.localName === "a" && node.getAttribute("href")?.trim();
    if (href) node.setAttribute("data-ref", href);
    if (node.localName === "image" || node.localName === "img") {
      const link = image(
        node.getAttribute("src") || node.getAttribute("href") || node.getAttribute("xlink:href") || "",
      );
      if (!link) {
        node.removeAttribute("src");
        continue;
      }
      const img = doc.createElementNS("http://www.w3.org/1999/xhtml", "img");
      img.setAttribute("src", link);
      img.setAttribute("alt", node.getAttribute("alt") || "");
      if (node.parentElement?.localName === "svg") node.parentElement.replaceWith(img);
      else node.replaceWith(img);
    }
  }
  numberTree(body, `${spine}!/${2 * (index + 1)}`);
  const safe = purify.sanitize(body.innerHTML, {
    ALLOWED_TAGS: [
      "a",
      "header",
      "footer",
      "nav",
      "main",
      "address",
      "abbr",
      "kbd",
      "samp",
      "var",
      "q",
      "del",
      "ins",
      "mark",
      "caption",
      "tfoot",
      "time",
      "article",
      "aside",
      "blockquote",
      "br",
      "cite",
      "code",
      "dd",
      "div",
      "dl",
      "dt",
      "em",
      "figcaption",
      "figure",
      "h1",
      "h2",
      "h3",
      "h4",
      "h5",
      "h6",
      "hr",
      "i",
      "img",
      "li",
      "ol",
      "p",
      "pre",
      "section",
      "span",
      "strong",
      "b",
      "u",
      "s",
      "sub",
      "sup",
      "table",
      "tbody",
      "td",
      "th",
      "thead",
      "tr",
      "ul",
      "ruby",
      "rt",
      "small",
    ],
    ALLOWED_ATTR: [
      "alt",
      "class",
      "data-cfi",
      "data-type",
      "start",
      "value",
      "data-ref",
      "data-anchor",
      "lang",
      "src",
      "dir",
      "colspan",
      "rowspan",
    ],
    ADD_URI_SAFE_ATTR: ["data-type", "start", "value", "data-cfi", "data-ref", "data-anchor"],
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
    ALLOWED_URI_REGEXP: /^blob:/i,
    RETURN_DOM_FRAGMENT: true,
  });
  if (!safe) throw new Error(tr("Could not read chapter."));
  for (const img of safe.querySelectorAll("img"))
    if (!img.getAttribute("src")?.startsWith("blob:")) img.remove();
  return safe;
}
