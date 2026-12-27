import brazil from "flag-icons/flags/4x3/br.svg?no-inline";
import spain from "flag-icons/flags/4x3/es.svg?no-inline";
import unitedStates from "flag-icons/flags/4x3/us.svg?no-inline";
import { useCallback, useId, useRef, useState } from "react";
import { language, languages, switchLanguage, tr } from "../i18n";

const flags = { en: unitedStates, pt: brazil, es: spain } satisfies Record<keyof typeof languages, string>;

function Flag({ code }: Readonly<{ code: keyof typeof languages }>) {
  return <img className="language-flag" src={flags[code]} alt="" width="24" height="18" />;
}

const choices = Object.keys(languages) as (keyof typeof languages)[];
export function Language() {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLFieldSetElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const id = useId();
  const attachMenu = useCallback((node: HTMLDivElement | null) => {
    if (!node) return;
    node.querySelector<HTMLButtonElement>('[aria-checked="true"]')?.focus({ preventScroll: true });
    const controller = new AbortController();
    document.addEventListener(
      "pointerdown",
      (event) => {
        if (!root.current?.contains(event.target as Node)) setOpen(false);
      },
      { signal: controller.signal },
    );
    return () => controller.abort();
  }, []);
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
    >
      <button
        type="button"
        ref={trigger}
        className="language-current"
        aria-label={`${tr("Language")}: ${languages[language]}`}
        aria-haspopup="menu"
        aria-controls={id}
        aria-expanded={open}
        onKeyDown={(event) => {
          if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
          event.preventDefault();
          setOpen(true);
        }}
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
        ref={open ? attachMenu : undefined}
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
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                event.stopPropagation();
                close();
                return;
              }
              if (!["ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) return;
              event.preventDefault();
              const items = Array.from(event.currentTarget.parentElement?.querySelectorAll("button") ?? []);
              const index = items.indexOf(event.currentTarget);
              let next = index + (event.key === "ArrowUp" ? -1 : 1);
              if (event.key === "Home") next = 0;
              if (event.key === "End") next = items.length - 1;
              items[(next + items.length) % items.length]?.focus();
            }}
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
