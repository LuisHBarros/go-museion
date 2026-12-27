import { useRef, useState } from "react";
import { locale, tr } from "../i18n";

const months = Array.from({ length: 12 }, (_, i) =>
  new Date(2000, i, 1).toLocaleString(locale, { month: "long" }),
);
function iso(date: Date) {
  return date.toISOString().slice(0, 10);
}
function monthStart(year: number, month: number) {
  const date = new Date(0);
  date.setUTCFullYear(year, month, 1);
  return date;
}

export function PublicationDate({ initial }: Readonly<{ initial: string }>) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [value, setValue] = useState(initial);
  const [month, setMonth] = useState(0);
  const [year, setYear] = useState("");
  const today = new Date();
  const now = monthStart(today.getFullYear(), today.getMonth());
  now.setUTCDate(today.getDate());
  const valid = /^\d{1,4}$/.test(year) && Number(year) > 0;
  const first = monthStart(Number(year), month);
  const count = (monthStart(Number(year), month + 1).getTime() - first.getTime()) / 86400000;
  function move(delta: number) {
    const next = monthStart(Number(year), month + delta);
    setYear(String(next.getUTCFullYear()));
    setMonth(next.getUTCMonth());
  }
  function choose(date: string) {
    setValue(date);
    dialog.current?.close();
  }
  return (
    <>
      <div className="f publication">
        <label htmlFor="published-at">{tr("First published")}</label>
        <input
          id="published-at"
          name="published_at"
          type="date"
          max="9999-12-31"
          value={value}
          onChange={(e) => setValue(e.target.value)}
        />
        <button
          type="button"
          aria-label={tr("Choose publication date")}
          aria-haspopup="dialog"
          onClick={() => {
            const start = value ? new Date(value) : now;
            setYear(String(start.getUTCFullYear()));
            setMonth(start.getUTCMonth());
            dialog.current?.setAttribute("closedby", "any");
            dialog.current?.showModal();
          }}
        >
          <svg
            viewBox="0 0 24 24"
            width="21"
            height="21"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <rect x="3" y="5" width="18" height="16" rx="4" />
            <path d="M7 3v4m10-4v4M3 10h18M8 14h2m4 0h2m-8 3h2" />
          </svg>
        </button>
      </div>
      <dialog className="calendar" ref={dialog} aria-label={tr("Publication date")}>
        <div className="calendar-top">
          <button
            type="button"
            aria-label={tr("Previous month")}
            disabled={!valid || (Number(year) === 1 && month === 0)}
            onClick={() => move(-1)}
          >
            ‹
          </button>
          <select aria-label={tr("Month")} value={month} onChange={(e) => setMonth(Number(e.target.value))}>
            {months.map((name, i) => (
              <option key={name} value={i}>
                {name}
              </option>
            ))}
          </select>
          <input
            aria-label={tr("Year")}
            type="text"
            inputMode="numeric"
            maxLength={4}
            value={year}
            onFocus={(e) => e.target.select()}
            onChange={(e) => setYear(e.target.value.replace(/\D/g, ""))}
            onKeyDown={(e) => {
              if (e.key === "Enter") e.preventDefault();
            }}
          />
          <button
            type="button"
            aria-label={tr("Next month")}
            disabled={!valid || (Number(year) === 9999 && month === 11)}
            onClick={() => move(1)}
          >
            ›
          </button>
        </div>
        <div className="calendar-days">
          {[tr("Su"), tr("Mo"), tr("Tu"), tr("We"), tr("Th"), tr("Fr"), tr("Sa")].map((day) => (
            <span key={day}>{day}</span>
          ))}
          {valid ? (
            Array.from({ length: count }, (_, i) => {
              const date = iso(new Date(first.getTime() + i * 86400000));
              return (
                <button
                  key={date}
                  type="button"
                  style={i === 0 ? { gridColumnStart: first.getUTCDay() + 1 } : undefined}
                  aria-label={date}
                  aria-pressed={date === value}
                  aria-current={date === iso(now) ? "date" : undefined}
                  onClick={() => choose(date)}
                >
                  {i + 1}
                </button>
              );
            })
          ) : (
            <p>{tr("Enter a year from 1 to 9999.")}</p>
          )}
        </div>
        <div className="calendar-actions">
          <button type="button" onClick={() => choose("")}>
            {tr("Clear")}
          </button>
          <button type="button" onClick={() => choose(iso(now))}>
            {tr("Today")}
          </button>
          <button type="button" onClick={() => dialog.current?.close()}>
            {tr("Cancel")}
          </button>
        </div>
      </dialog>
    </>
  );
}
