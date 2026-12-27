import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Schema } from "../api/client";
import { bookCount, tr } from "../i18n";
import { useData, useOwner, usePages } from "../ui/data";
import { Dialog, Lens, More, Shelf, State } from "../ui/parts";
import { filters, libraryURL } from "../ui/url";

type Field = keyof typeof filters | "format" | "sort";
const defaults = {
  format: tr("Everything"),
  author: tr("anyone"),
  genre: tr("any genre"),
  publisher: tr("any publisher"),
  series: tr("any series"),
  sort: tr("from A to Z"),
};
const formats: Record<string, string> = {
  "cbz,cbr": tr("Comics"),
  "epub,pdf": tr("Novels and other books"),
  epub: tr("EPUB files"),
  pdf: tr("PDF files"),
  cbz: tr("CBZ files"),
  cbr: tr("CBR files"),
};
const sorts: Record<string, string> = {
  title: tr("from A to Z"),
  newest: tr("newest first"),
  series: tr("in reading order"),
};
function Filter({ field, update }: { field: Field; update: (name: string, value: string) => void }) {
  const [params] = useSearchParams();
  const [open, set] = useState(false);
  const [search, find] = useState("");
  const anchor = useRef<HTMLButtonElement>(null);
  const simple = field === "format" || field === "sort";
  const value = params.getAll(field).join(",") || (field === "sort" && params.has("series") ? "series" : "");
  const path = simple ? "" : "/library/" + filters[field];
  const current = useData<Schema["Series"]>(path + "/" + value, !simple && /^[1-9]\d*$/.test(value), 300000);
  const options = usePages<Schema["Series"]>(path + "?limit=200", open && !simple);
  const namedChoices = Object.fromEntries(
    (options.data?.pages.flatMap((p) => p.items) ?? []).map((item) => [String(item.id), item.name]),
  );
  const filterChoices = field === "sort" ? sorts : namedChoices;
  const choices = field === "format" ? formats : filterChoices;
  const label = Object.hasOwn(choices, value) ? choices[value] : (current.data?.name ?? defaults[field]);
  const close = () => {
    set(false);
    find("");
  };
  useEffect(() => {
    if (!open) return;
    const box = anchor.current!.getBoundingClientRect();
    const picker = document.getElementById("picker")!;
    picker.style.left = Math.max(16, Math.min(box.left - 26, innerWidth - 346)) + "px";
    picker.style.top = Math.max(16, Math.min(box.bottom + 6, innerHeight - 456)) + "px";
  }, [open]);
  return (
    <span>
      <button
        type="button"
        aria-label={tr(field) + " · " + label}
        aria-haspopup="dialog"
        ref={anchor}
        onClick={() => set(true)}
      >
        {label}
      </button>
      {open && (
        <Dialog id="picker" title={tr(field)} close={close}>
          {!simple && (
            <input
              id="picker-q"
              aria-label={tr("Find ") + tr(field)}
              placeholder={tr("Find ") + tr(field)}
              value={search}
              onChange={(e) => find(e.target.value)}
            />
          )}
          <div id="picker-list">
            {Object.entries(field === "sort" ? choices : { "": defaults[field], ...choices }).map(
              ([id, name]) =>
                (id === "series" && !params.has("series")) ||
                !name.toLowerCase().includes(search.toLowerCase()) ? null : (
                  <button
                    type="button"
                    key={id}
                    onClick={() => {
                      update(field, id);
                      close();
                    }}
                  >
                    {name}
                    {id === value && " ✓"}
                  </button>
                ),
            )}
            {!simple && (
              <>
                {options.error?.message}
                <More query={options} />
              </>
            )}
          </div>
        </Dialog>
      )}
    </span>
  );
}
export default function Library() {
  const [params, set] = useSearchParams();
  const owner = useOwner();
  const [more, setMore] = useState(false);
  const wide = more || params.has("publisher") || params.has("series");
  const update = (key: string, value: string) => {
    const next = new URLSearchParams(params);
    if (key === "series") next.delete("sort");
    if (value) next.set(key, value);
    else next.delete(key);
    set(next, { replace: key === "q" });
  };
  const filter = (field: Field) => <Filter field={field} update={update} />;
  const q = params.get("q") ?? "";
  const short = [...q.trim()].length === 1;
  const books = usePages<Schema["Book"]>(libraryURL(params), !short);
  const total = books.data?.pages[0].total;
  const countLabel = total === undefined ? "" : bookCount(total);
  return (
    <main id="screen-library">
      <div className="ask">
        <h1 className="only-read">{tr("Library")}</h1>
        <p className="sentence">
          {filter("format")} {tr("in")} {filter("genre")}
          {tr(", by")} {filter("author")},{" "}
          {wide && (
            <>
              {tr("from")} {filter("series")} {tr("and")} {filter("publisher")},{" "}
            </>
          )}
          {filter("sort")}.
        </p>
        <div className="seek">
          <label>
            <Lens />
            <input
              id="lib-q"
              type="search"
              maxLength={100}
              aria-label={tr("Search the library")}
              placeholder={tr("Title, author, series or publisher")}
              value={q}
              onChange={(e) => update("q", e.target.value)}
            />
          </label>
          <output>{short ? tr("Type at least two letters.") : countLabel}</output>
          {!wide && (
            <button type="button" className="under" onClick={() => setMore(true)}>
              {tr("More filters")}
            </button>
          )}
          {params.size > 0 && (
            <button
              type="button"
              className="under"
              onClick={() => {
                setMore(false);
                set({});
              }}
            >
              {tr("Clear all")}
            </button>
          )}
          {owner && (
            <Link className="under" id="lib-add" to="/app/admin">
              {tr("Add books")}
            </Link>
          )}
        </div>
      </div>
      {!short &&
        (books.data ? (
          <>
            <Shelf books={books.data.pages.flatMap((page) => page.items)} />
            <More query={books} />
            {!total && (
              <section className="none">
                <h2>{params.size ? tr("No books match those words") : tr("Your shelves are empty")}</h2>
              </section>
            )}
          </>
        ) : (
          <State query={books} />
        ))}
    </main>
  );
}
