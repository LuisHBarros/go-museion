import brazil from "flag-icons/flags/4x3/br.svg?no-inline";
import spain from "flag-icons/flags/4x3/es.svg?no-inline";
import unitedStates from "flag-icons/flags/4x3/us.svg?no-inline";
import { useEffect, useId, useRef, useState } from "react";
import { language, languages, switchLanguage, tr } from "../i18n";

const flags = { en: unitedStates, pt: brazil, es: spain } satisfies Record<keyof typeof languages, string>;

function Flag({ code }: { code: keyof typeof languages }) {
  return <img className="language-flag" src={flags[code]} alt="" width="24" height="18" />;
}

const choices = Object.keys(languages) as (keyof typeof languages)[];
export function Language() {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLFieldSetElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const id = useId();
  useEffect(() => {
    if (!open) return;
    list.current?.querySelector<HTMLButtonElement>('[aria-checked="true"]')?.focus({ preventScroll: true });
    function outside(e: PointerEvent) {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    }
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);
  function close() {
    setOpen(false);
    trigger.current?.focus();
  }
  return (
    <fieldset
      className="language-picker"
      ref={root}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false);
      }}
      onKeyDown={(e) => {
        if (open && e.key === "Escape") {
          e.stopPropagation();
          close();
          return;
        }
        if (!["ArrowUp", "ArrowDown", "Home", "End"].includes(e.key)) return;
        e.preventDefault();
        if (!open) {
          setOpen(true);
          return;
        }
        const items = Array.from(list.current?.querySelectorAll("button") ?? []);
        const i = items.indexOf(document.activeElement as HTMLButtonElement);
        const next =
          e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : i + (e.key === "ArrowUp" ? -1 : 1);
        items[(next + items.length) % items.length]?.focus();
      }}
    >
      <button
        type="button"
        ref={trigger}
        className="language-current"
        aria-label={`${tr("Language")}: ${languages[language]}`}
        aria-haspopup="menu"
        aria-controls={id}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Flag code={language} />
        <span>{languages[language]}</span>
        <svg className="language-arrow" viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
          <path
            d="m4 6 4 4 4-4"
            stroke="currentColor"
            strokeWidth="1.6"
            fill="none"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </button>
      <div
        id={id}
        ref={list}
        className="language-list"
        role="menu"
        aria-label={tr("Language")}
        hidden={!open}
      >
        {choices.map((code) => (
          <button
            key={code}
            type="button"
            role="menuitemradio"
            aria-checked={code === language}
            tabIndex={-1}
            lang={code === "pt" ? "pt-BR" : code}
            onClick={() => (code === language ? close() : switchLanguage(code))}
          >
            <Flag code={code} />
            {languages[code]}
            {code === language && (
              <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16">
                <path
                  d="m2 8 4 4 8-8"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.8"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
            )}
          </button>
        ))}
      </div>
    </fieldset>
  );
}
