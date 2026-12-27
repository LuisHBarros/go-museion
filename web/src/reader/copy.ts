import { tr } from "../i18n";
import { el, type Notify } from "./pages";

// EPUB pages live in a shadow root, so both formats carry this style with them.
export const copyStyle = `
  .copy-code{position:absolute;display:grid;place-items:center;width:34px;height:34px;padding:0;border:1px solid light-dark(#0002,#fff3);border-radius:10px;background:light-dark(#fff,#2a2c2b);color:light-dark(#1c1e1d,#d6d8d6);cursor:pointer;opacity:0}
  .copy-code svg{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.6;stroke-linecap:round;stroke-linejoin:round}
  .copy-code:focus-visible{outline:2px solid currentColor}
  :is(.window,.pg):hover .copy-code,.copy-code:focus-visible{opacity:1}
  @media (hover:none){.copy-code{width:44px;height:44px;opacity:1}}
`;

// The label is an attribute: text inside the page would end up in quotes and selections.
export function copyButton(code: () => string, notify: Notify) {
  const button = el("button", "copy-code");
  button.type = "button";
  button.title = tr("Copy code");
  button.setAttribute("aria-label", button.title);
  button.innerHTML =
    '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 9h10.500v10.500H9zM15 9V4.500H4.500V15H9"/></svg>';
  button.onclick = () => {
    // Books indent with no-break spaces, which no compiler accepts.
    navigator.clipboard.writeText(code().replaceAll("\u00a0", " ")).then(
      () => notify(tr("Code copied.")),
      () => notify(tr("Couldn’t copy the code.")),
    );
  };
  return button;
}
