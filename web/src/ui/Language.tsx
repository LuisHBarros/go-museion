import { useEffect, useId, useRef, useState } from "react";
import { language, languages, switchLanguage, tr } from "../i18n";

function Flag({ code }: { code: string }) {
  return (
    <svg className="language-flag" aria-hidden="true" viewBox="0 0 30 20" width="24" height="16">
      {code === "pt" ? (
        <>
          <path fill="#009c3b" d="M0 0h30v20H0z" />
          <path fill="#ffdf00" d="M2 10 15 2 28 10 15 18Z" />
          <circle cx="15" cy="10" r="5" fill="#002776" />
          <path d="M10.2 8.6Q15 8 19.6 12" stroke="white" strokeWidth="1" fill="none" />
          <path fill="white" d="M13 11h.7v.7H13zm2 2h.7v.7H15zm2-6h.7v.7H17z" />
        </>
      ) : code === "es" ? (
        <>
          <path fill="#aa151b" d="M0 0h30v20H0z" />
          <path fill="#f1bf00" d="M0 5h30v10H0z" />
          <path fill="#aa151b" d="M6 9h4v2a2 2 0 0 1-4 0zm0-2 1 .6 1-1 1 1L10 7l-.4 1.5H6.4z" />
          <path stroke="#fff" d="M5 9v4m6-4v4M8 9v3M6 10h4" />
        </>
      ) : (
        <>
          <path fill="white" d="M0 0h30v20H0z" />
          <path
            stroke="#b22234"
            strokeWidth="1.54"
            d="M0 .77h30M0 3.85h30M0 6.92h30M0 10h30M0 13.08h30M0 16.15h30M0 19.23h30"
          />
          <path fill="#3c3b6e" d="M0 0h13v10.77H0z" />
          <path
            stroke="white"
            strokeWidth=".85"
            strokeLinecap="round"
            strokeDasharray=".1 1.9"
            d="M1.4 1.4h11M2.4 3.4h9M1.4 5.4h11M2.4 7.4h9M1.4 9.4h11"
          />
        </>
      )}
    </svg>
  );
}

const choices = Object.entries(languages);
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
        {choices.map(([code, label]) => (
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
            {label}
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
