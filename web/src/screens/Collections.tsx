import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { allPages, type Schema } from "../api/client";
import { type as typeText } from "../motion";
import { refresh, send, useData } from "../ui/data";
import { Fan } from "../ui/Fan";
import { State } from "../ui/parts";
export default function Collections() {
  const list = useQuery(allPages<Schema["CollectionList"]>("/collections?limit=200"));
  const loved = useData<Schema["BookSummaryList"]>("/me/favorites?limit=4");
  const [adding, setAdding] = useState<{ id: number; name: string }[]>([]);
  const [error, setError] = useState("");
  return (
    <main id="screen-collections">
      <div className="ask gather">
        <h1>Your collections</h1>
        <p>Only you can see them.</p>
        <form
          id="new-form"
          onSubmit={async (e) => {
            e.preventDefault();
            const form = e.currentTarget,
              name = String(new FormData(form).get("name")).trim();
            if (!name) return;
            const id = -Date.now();
            setError("");
            setAdding((rows) => [...rows, { id, name }]);
            form.reset();
            try {
              await send("/collections", "POST", { name });
              await refresh("/collections");
            } catch (e) {
              setError((e as Error).message);
            } finally {
              setAdding((rows) => rows.filter((row) => row.id !== id));
            }
          }}
        >
          <input
            required
            maxLength={100}
            id="new-name"
            name="name"
            placeholder="Name a new collection"
            aria-label="Name a new collection"
          />
          <button type="submit" className="under">
            Create
          </button>
        </form>
        <p className="err" role="alert">
          {error}
        </p>
      </div>
      {!list.data ? (
        <State query={list} />
      ) : (
        <ul className="fans">
          <li className="loved">
            <Link to="/app/favorites">
              <Fan urls={loved.data?.items.map((b) => b.cover_url)} />
              <b>
                Favorites <span style={{ color: "var(--heart)" }}>♥</span>
              </b>
              <small>{loved.data?.total ?? 0} books</small>
            </Link>
          </li>
          {adding.map((row) => (
            <li key={row.id} style={{ textAlign: "center" }}>
              <Fan />
              <b
                ref={(el) => {
                  if (el) return typeText(el);
                }}
              >
                {row.name}
              </b>
              <small>Creating…</small>
            </li>
          ))}
          {list.data.items.map((c) => (
            <li key={c.id} className="dealt">
              <Link to={"/app/collections/" + c.id}>
                <Fan urls={c.cover_urls} />
                <b>{c.name}</b>
                <small>
                  {c.book_count} {c.book_count === 1 ? "book" : "books"}
                </small>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}
