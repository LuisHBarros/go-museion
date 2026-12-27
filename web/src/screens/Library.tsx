import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Schema } from "../api/client";
import { useData, useOwner, usePages } from "../ui/data";
import { Dialog, Lens, More, Shelf, State } from "../ui/parts";
import { filters, libraryURL } from "../ui/url";

type Field = keyof typeof filters | "format" | "sort";
const defaults = {
  format: "Everything",
  author: "anyone",
  genre: "any genre",
  publisher: "any publisher",
  series: "any series",
  sort: "from A to Z",
};
const formats: Record<string, string> = {
  "cbz,cbr": "Comics",
  "epub,pdf": "Novels and other books",
  epub: "EPUB files",
  pdf: "PDF files",
  cbz: "CBZ files",
  cbr: "CBR files",
};
const sorts: Record<string, string> = {
  title: "from A to Z",
  newest: "newest first",
  series: "in reading order",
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
  const choices =
    field === "format"
      ? formats
      : field === "sort"
        ? sorts
        : Object.fromEntries(
            (options.data?.pages.flatMap((p) => p.items) ?? []).map((x) => [String(x.id), x.name]),
          );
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
        aria-label={field + " · " + label}
        aria-haspopup="dialog"
        ref={anchor}
        onClick={() => set(true)}
      >
        {label}
      </button>
      {open && (
        <Dialog id="picker" title={field} close={close}>
          {!simple && (
            <input
              id="picker-q"
              aria-label={"Find " + field}
              placeholder={"Find " + field}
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
  const [more, show] = useState(false);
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
  return (
    <main id="screen-library">
      <div className="ask">
        <h1 className="only-read">Library</h1>
        <p className="sentence">
          {filter("format")} in {filter("genre")}, by {filter("author")},{" "}
          {wide && (
            <>
              from {filter("series")} and {filter("publisher")},{" "}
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
              aria-label="Search the library"
              placeholder="Title, author, series or publisher"
              value={q}
              onChange={(e) => update("q", e.target.value)}
            />
          </label>
          <p role="status">
            {short
              ? "Type at least two letters."
              : total !== undefined
                ? total + (total === 1 ? " book" : " books")
                : ""}
          </p>
          {!wide && (
            <button type="button" className="under" onClick={() => show(true)}>
              More filters
            </button>
          )}
          {params.size > 0 && (
            <button
              type="button"
              className="under"
              onClick={() => {
                show(false);
                set({});
              }}
            >
              Clear all
            </button>
          )}
          {owner && (
            <Link className="under" id="lib-add" to="/app/admin">
              Add books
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
                <h2>{params.size ? "No books match those words" : "Your shelves are empty"}</h2>
              </section>
            )}
          </>
        ) : (
          <State query={books} />
        ))}
    </main>
  );
}
