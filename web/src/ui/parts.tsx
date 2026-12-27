import { type CSSProperties, type ReactNode, useCallback, useState, ViewTransition } from "react";
import { Link } from "react-router";
import { api, queryClient, type Schema } from "../api/client";
import { tr } from "../i18n";
import { useData, useDelayedSearch } from "./data";
export type Volume = Schema["BookSummary"] | Schema["Book"];
export const by = (book: Volume) => book.authors?.join(", ") ?? "";
export function Cover({
  book,
  large = false,
  lazy = false,
  fly = true,
}: Readonly<{
  book: Volume;
  large?: boolean;
  lazy?: boolean;
  fly?: boolean;
}>) {
  const [retry, setRetry] = useState<string | null>();
  const src = retry === undefined ? book.cover_url : retry;
  const separator = src?.includes("?") ? "&" : "?";
  const srcSet = large && src ? `${src} 300w, ${src}${separator}size=600 600w` : undefined;
  const content = (
    <span className="cover">
      {src ? (
        <img
          src={src}
          srcSet={srcSet}
          sizes={large ? "(max-width:700px) 70vw, 430px" : undefined}
          width="300"
          height="450"
          loading={lazy ? "lazy" : "eager"}
          alt=""
          onError={async () => {
            if (retry !== undefined) return setRetry(null);
            try {
              const b = await api<Volume>("/library/books/" + book.id);
              setRetry(b.cover_url && b.cover_url !== src ? b.cover_url : null);
            } catch {
              setRetry(null);
            }
          }}
        />
      ) : (
        <span className="plain">
          {book.title}
          <small>{by(book)}</small>
        </span>
      )}
    </span>
  );
  return fly ? <ViewTransition name={"cover-" + book.id}>{content}</ViewTransition> : content;
}
export function Card({
  book,
  index = 0,
  fly = true,
}: Readonly<{ book: Volume; index?: number; fly?: boolean }>) {
  const path = "/library/books/" + book.id;
  const prefetch = () => {
    void import("../screens/Book");
    void queryClient.prefetchQuery({ queryKey: [path], queryFn: () => api(path) });
  };
  return (
    <Link to={"/app/books/" + book.id} onFocus={prefetch} onPointerEnter={prefetch} aria-label={book.title}>
      <Cover book={book} lazy={index >= 6} fly={fly} />
      <span className="about-book">
        <b>{book.title}</b>
        <small>{by(book)}</small>
      </span>
    </Link>
  );
}
export function Shelf({
  books,
  wide = true,
  exclude = [],
}: Readonly<{
  books: Volume[];
  wide?: boolean;
  exclude?: number[];
}>) {
  return (
    <ul className={wide ? "shelf wide" : "shelf"}>
      {books.map((book, i) => (
        <li key={book.id} className="dealt" style={{ "--i": i % 6 } as CSSProperties}>
          <Card book={book} index={i} fly={!exclude.includes(book.id)} />
        </li>
      ))}
    </ul>
  );
}
export function Progress({ percent, label }: Readonly<{ percent: number; label?: string }>) {
  const d = "M2 5.4C40 3.2 78 6.8 118 5c42-1.8 80 1.9 120-.3";
  return (
    <div className="along">
      <svg viewBox="0 0 240 10" preserveAspectRatio="none" aria-hidden="true">
        <path d={d} />
        <path className="inked" pathLength="1" d={d} style={{ strokeDashoffset: 1 - percent }} />
      </svg>
      <span>
        {Math.round(percent * 100)}
        {tr("% read")}
        {label}
      </span>
    </div>
  );
}
export function Arrow() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d="m9 5.5 6.5 6.5L9 18.5" />
    </svg>
  );
}
export function Lens() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d="M10.6 4.3c4-.1 6.5 2.7 6.4 6.2-.1 3.7-2.9 6.3-6.3 6.3-3.8 0-6.5-2.8-6.4-6.3.1-3.5 2.7-6.1 6.3-6.2zM15.4 15.3l4.7 4.8" />
    </svg>
  );
}
export function Dialog({
  id,
  title,
  children,
  close,
  style,
}: Readonly<{
  id?: string;
  title: string;
  children: ReactNode;
  close: () => void;
  style?: CSSProperties;
}>) {
  const ref = useCallback((node: HTMLDialogElement | null) => {
    if (!node) return;
    node.showModal();
  }, []);
  return (
    <dialog
      ref={ref}
      id={id}
      style={style}
      aria-label={title}
      onCancel={close}
      onPointerDown={(e) => {
        if (e.target === e.currentTarget) {
          const b = e.currentTarget.getBoundingClientRect();
          if (e.clientX < b.left || e.clientX > b.right || e.clientY < b.top || e.clientY > b.bottom) close();
        }
      }}
    >
      {children}
      <button type="button" aria-label={tr("Close")} className="close" onClick={close}>
        ×
      </button>
    </dialog>
  );
}
export function Search({
  close,
  select,
}: Readonly<{ close: () => void; select?: (b: Schema["Book"]) => void }>) {
  const { text, query: q, input, change } = useDelayedSearch();
  const valid = [...q].length >= 2;
  const results = useData<Schema["BookList"]>("/library/books?limit=15&q=" + encodeURIComponent(q), valid);
  const summary = results.data ? results.data.total + tr(" results") : tr("Searching…");
  const status = results.error?.message ?? summary;
  return (
    <Dialog title={tr("Search the library")} close={close} id="find">
      <div id="find-form">
        <input
          id="find-q"
          ref={input}
          aria-label={tr("Search the library")}
          type="search"
          placeholder={tr("Search the library")}
          maxLength={100}
          value={text}
          onChange={(e) => change(e.target.value)}
        />
      </div>
      <output id="find-note">{valid ? status : tr("Type at least two letters.")}</output>
      <ul id="found">
        {results.data?.items.map((b) => {
          const row = (
            <>
              <Cover book={b} fly={false} />
              <span>
                <b>{b.title}</b>
                <small>{by(b)}</small>
              </span>
            </>
          );
          return (
            <li key={b.id}>
              {select ? (
                <button type="button" onClick={() => select(b)}>
                  {row}
                </button>
              ) : (
                <Link to={"/app/books/" + b.id}>{row}</Link>
              )}
            </li>
          );
        })}
      </ul>
      {valid && !select && (
        <Link className="under" to={"/app/library?q=" + encodeURIComponent(q)}>
          {tr("See all results")}
        </Link>
      )}
    </Dialog>
  );
}
export function State({ query }: Readonly<{ query: { error: Error | null; refetch: () => unknown } }>) {
  return (
    <section className="none">
      {query.error ? (
        <>
          <h2>
            <output>{query.error.message}</output>
          </h2>
          <button type="button" className="under" onClick={() => query.refetch()}>
            {tr("Try again")}
          </button>
        </>
      ) : (
        <output>{tr("Loading…")}</output>
      )}
    </section>
  );
}
export function More({
  query,
}: Readonly<{
  query: { hasNextPage: boolean; isFetchingNextPage: boolean; fetchNextPage: () => unknown };
}>) {
  return query.hasNextPage ? (
    <div className="all">
      <button
        type="button"
        className="pill"
        disabled={query.isFetchingNextPage}
        onClick={() => query.fetchNextPage()}
      >
        {tr("Show more")}
      </button>
    </div>
  ) : null;
}
