import { type InfiniteData, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useParams } from "react-router";
import { ApiError, allPages, api, queryClient, type Schema } from "../api/client";
import { bookCount, locale, tr } from "../i18n";
import { burst, draw, erase } from "../motion";
import { change } from "../ui/changes";
import { refresh, send, useData, useOwner } from "../ui/data";
import { Arrow, by, Cover, Dialog, Progress, Shelf, State } from "../ui/parts";
import "../styles/book.css";

function Keep({ id, close }: Readonly<{ id: number; close: () => void }>) {
  const path = "/collections?limit=200&contains=" + id;
  const list = useQuery(allPages<Schema["CollectionList"]>(path));
  const [error, setError] = useState("");
  const toggle = (c: Schema["Collection"]) =>
    change<Schema["CollectionList"]>(
      path,
      (data) => ({
        ...data,
        items: data.items.map((r) =>
          r.id !== c.id
            ? r
            : { ...r, contains: !c.contains, book_count: r.book_count + (c.contains ? -1 : 1) },
        ),
      }),
      () => send("/collections/" + c.id + "/books/" + id, c.contains ? "DELETE" : "PUT"),
      "/collections",
    );
  return (
    <Dialog title={tr("Keep it in")} id="keep" close={close}>
      <h2>{tr("Keep it in")}</h2>
      <ul id="keep-list">
        {list.data?.items.map((c) => (
          <li key={c.id}>
            <button
              type="button"
              aria-pressed={!!c.contains}
              className={c.contains ? "ticked" : ""}
              onClick={(e) => {
                const mark = e.currentTarget.querySelector("path")!;
                if (c.contains) erase(mark, () => {});
                else draw(mark);
                void toggle(c);
              }}
            >
              <span>
                {c.name}
                <small>{bookCount(c.book_count)}</small>
              </span>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path pathLength="1" d="M5 12.8 9.7 17.7Q14 10 19.3 6" />
              </svg>
            </button>
          </li>
        ))}
      </ul>
      <form
        id="keep-form"
        onSubmit={async (e) => {
          e.preventDefault();
          const form = e.currentTarget;
          try {
            setError("");
            const c = await send<Schema["Collection"]>("/collections", "POST", {
              name: new FormData(form).get("name"),
            });
            form.reset();
            await send("/collections/" + c.id + "/books/" + id, "PUT");
          } catch (error) {
            setError((error as Error).message);
          } finally {
            void refresh("/collections");
          }
        }}
      >
        <input
          aria-label={tr("Name a new collection")}
          name="name"
          placeholder={tr("Name a new collection")}
          required
          maxLength={100}
        />
        <button type="submit" className="under">
          {tr("Create")}
        </button>
      </form>
      <p className="err" role="alert">
        {error || list.error?.message}
      </p>
    </Dialog>
  );
}
const heart =
  "M12 20.2C7.4 16.7 3.6 13.4 3.5 9.2c0-2.9 2-5 4.5-5 1.7 0 3.1 1 4 2.7.9-1.7 2.4-2.7 4.1-2.7 2.5 0 4.4 2.1 4.4 5-.1 4.2-3.9 7.5-8.5 11z";
function Fact({ kind, id }: Readonly<{ kind: string; id: number }>) {
  const item = useData<Schema["Series"]>(
    "/library/" + (kind === "series" ? kind : kind + "s") + "/" + id,
    true,
    300000,
  );
  return item.data ? (
    <>
      <Link className="to" to={"/app/library?" + kind + "=" + id}>
        {item.data.name}
      </Link>
      {" · "}
    </>
  ) : null;
}
function Related({ book }: Readonly<{ book: Schema["Book"] }>) {
  const series = book.series_id;
  const author = book.author_ids[0];
  const others = useData<Schema["BookList"]>(
    "/library/books?limit=7&" + (series ? "sort=series&series_id=" + series : "author_id=" + author),
    !!(series || author),
  );
  const books = others.data?.items.filter((b) => b.id !== book.id).slice(0, 6);
  return books?.length ? (
    <section className="also">
      <h2>{series ? tr("In this series") : tr("More by ") + by(book)}</h2>
      <Shelf books={books} />
    </section>
  ) : null;
}
export default function Book() {
  const { id } = useParams();
  const owner = useOwner();
  const [keep, setKeep] = useState(false),
    [menu, setMenu] = useState(false);
  const path = "/library/books/" + id,
    read = "/app/books/" + id + "/read",
    fav = "/me/favorites/ids?book_id=" + id,
    marks = path + "/bookmarks?limit=200",
    progress = path + "/progress";
  const details = useQuery({
    queryKey: [path],
    queryFn: () => api<Schema["Book"]>(path),
    placeholderData: () => {
      const lists = queryClient.getQueriesData<Schema["BookList"] | InfiniteData<Schema["BookList"]>>({
        predicate: ({ queryKey }) => String(queryKey[0]).startsWith("/library/books?"),
      });
      for (const [, data] of lists) {
        if (!data) continue;
        const pages = "pages" in data ? data.pages : [data];
        for (const page of pages) {
          const book = page.items.find((b) => b.id === Number(id));
          if (book) return book;
        }
      }
    },
  });
  const favorites = useData<Schema["FavoriteIds"]>(fav);
  const bookmarks = useQuery(allPages<Schema["BookmarkList"]>(marks));
  const { data: p } = useQuery({
    queryKey: [progress],
    queryFn: async () => {
      try {
        return await api<Schema["Progress"]>(progress);
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e;
      }
    },
  });
  const book = details.data;
  if (details.error instanceof ApiError && details.error.status === 404) throw details.error;
  if (!book) return <State query={details} />;
  const liked = favorites.data?.book_ids.includes(book.id) ?? false;
  const firstPage = book.format === "pdf" ? "page:1" : "page:0";
  const start = book.format === "epub" ? "cfi:epubcfi(/6/2)" : firstPage;
  const resume = p?.finished ? tr("Read again") : tr("Continue reading");
  function finish(reset = false) {
    setMenu(false);
    const next = reset ? null : { locator: p?.locator ?? start, percent: 1, finished: true };
    void change(
      progress,
      () => next,
      () => send(progress, reset ? "DELETE" : "PUT", next ?? undefined),
      "/me/reading",
    );
  }
  function update(b: Schema["Bookmark"], note?: string) {
    void change<Schema["BookmarkList"]>(
      marks,
      (list) => ({
        ...list,
        items:
          note === undefined
            ? list.items.filter((m) => m.id !== b.id)
            : list.items.map((m) => (m.id === b.id ? { ...m, note } : m)),
      }),
      () =>
        send(
          path + "/bookmarks/" + b.id,
          note === undefined ? "DELETE" : "PUT",
          note === undefined ? undefined : { note },
        ),
      path + "/bookmarks",
    );
  }
  const authors = book.authors ?? [];
  return (
    <main id="screen-book">
      <article className="book">
        <div className="tell">
          <h1 id="book-title">{book.title}</h1>
          <p className="by">
            {book.author_ids.map((author, i) => (
              <span key={author}>
                {i ? ", " : tr("By ")}
                <Link className="to" to={"/app/library?author=" + author}>
                  {authors[i] || tr("Author")}
                </Link>
              </span>
            ))}
          </p>
          <div className="read">
            <Link className="pill" to={read + (p?.finished ? "?at=" + encodeURIComponent(start) : "")}>
              {p ? resume : tr("Start reading")}
              <Arrow />
            </Link>
            {p && <Progress percent={p.percent} />}
          </div>
          <div className="acts">
            <button
              type="button"
              aria-pressed={liked}
              disabled={!favorites.data}
              onClick={(e) => {
                if (!liked) burst(e.currentTarget.firstElementChild!, "var(--heart)");
                void change<Schema["FavoriteIds"]>(
                  fav,
                  (data) => ({
                    book_ids: liked
                      ? data.book_ids.filter((n) => n !== book.id)
                      : [...new Set([...data.book_ids, book.id])],
                  }),
                  () => send(path + "/favorite", liked ? "DELETE" : "PUT"),
                  "/me/favorites",
                );
              }}
            >
              <span className={liked ? "heart beat" : "heart"} aria-hidden="true">
                <svg aria-hidden="true" viewBox="0 0 24 24">
                  <path d={heart} />
                </svg>
                <svg aria-hidden="true" className="full" viewBox="0 0 24 24">
                  <path d={heart} />
                </svg>
              </span>
              {liked ? tr("Favorite") : tr("Add to favorites")}
            </button>
            <button type="button" onClick={() => setKeep(true)}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M4 5h4v14H4zM8 8h4v11H8M18 9v8M14 13h8" />
              </svg>
              {tr("Add to a collection")}
            </button>
            <div className="etc">
              <button type="button" aria-expanded={menu} onClick={() => setMenu(!menu)}>
                {tr("••• More")}
              </button>
              {menu && (
                <div className="menu">
                  <a href={path + "/file"} download>
                    {tr("Download")}
                  </a>
                  {!p?.finished && (
                    <button type="button" onClick={() => finish()}>
                      {tr("Mark as finished")}
                    </button>
                  )}
                  {p && (
                    <button type="button" onClick={() => finish(true)}>
                      {tr("Clear progress")}
                    </button>
                  )}
                  {owner && <Link to={"/app/books/" + id + "/edit"}>{tr("Edit the details")}</Link>}
                </div>
              )}
            </div>
          </div>
          <p className="what">{book.description}</p>
          <p className="facts">
            {book.series_id && <Fact kind="series" id={book.series_id} />}
            {book.publisher_id && <Fact kind="publisher" id={book.publisher_id} />}
            {book.genre_ids.map((g) => (
              <Fact key={g} kind="genre" id={g} />
            ))}
            {[
              book.format.toUpperCase(),
              book.language,
              book.published_at &&
                new Date(book.published_at).toLocaleDateString(locale, { timeZone: "UTC" }),
              book.isbn,
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
          {!!bookmarks.data?.items.length && (
            <section id="book-marks">
              <h2>{tr("Your bookmarks")}</h2>
              <ol>
                {bookmarks.data.items.map((m) => (
                  <li key={m.id}>
                    <Link className="at under" to={read + "?at=" + encodeURIComponent(m.locator)}>
                      {Math.round(m.percent * 100)}
                      {tr("% read")}
                    </Link>
                    <div>
                      {"quote" in m && !!m.quote && <q>{String(m.quote)}</q>}
                      <textarea
                        key={m.note}
                        aria-label={tr("Bookmark note")}
                        placeholder={tr("Add a note")}
                        rows={1}
                        maxLength={1000}
                        defaultValue={m.note}
                        onBlur={(e) => {
                          if (e.target.value !== m.note) update(m, e.target.value);
                        }}
                      />
                    </div>
                    <button
                      type="button"
                      className="drop"
                      onClick={(e) => {
                        erase(e.currentTarget.parentElement!, () => update(m), "var(--bg)");
                      }}
                    >
                      {tr("Remove")}
                    </button>
                  </li>
                ))}
              </ol>
            </section>
          )}
        </div>
        <div className="face">
          <Link to={read} aria-label={tr("Read ") + book.title}>
            <Cover book={book} large />
          </Link>
        </div>
      </article>
      <Related book={book} />
      {keep && <Keep id={book.id} close={() => setKeep(false)} />}
    </main>
  );
}
