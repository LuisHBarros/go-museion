import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useNavigate, useParams } from "react-router";
import { api, type Schema } from "../api/client";
import { bookCount, tr } from "../i18n";
import { erase } from "../motion";
import { change } from "../ui/changes";
import { refresh, report, send, toast } from "../ui/data";
import { Card, Search, State } from "../ui/parts";
import "../styles/collections.css";

type Detail = Schema["CollectionDetail"];
async function load(path: string) {
  const first = await api<Detail>(path + "?limit=200");
  const { books } = first;
  while (books.items.length < books.total) {
    const page = await api<Detail>(path + "?limit=200&offset=" + books.items.length);
    if (!page.books.items.length) break;
    books.items.push(...page.books.items);
  }
  return first;
}
export default function Collection() {
  const { id } = useParams();
  const path = "/collections/" + id;
  const query = useQuery({ queryKey: [path], queryFn: () => load(path) });
  const navigate = useNavigate();
  const [editing, edit] = useState(false),
    [adding, add] = useState(false);
  if (!query.data) return <State query={query} />;
  const { collection, books } = query.data;
  const save = (key: "name" | "description", value: string) => {
    if (collection[key] === value) return;
    void change<Detail>(
      path,
      (data) => ({ ...data, collection: { ...data.collection, [key]: value } }),
      ({ collection: { name, description } }) => send(path, "PUT", { name, description }),
      "/collections?",
    );
  };
  const reorder = (from: number, to: number) => {
    if (from === to || !books.items[from] || !books.items[to]) return;
    const id = books.items[from].id;
    void change<Detail>(
      path,
      (data) => {
        const items = [...data.books.items];
        const index = items.findIndex((b) => b.id === id);
        if (index !== -1) items.splice(to, 0, ...items.splice(index, 1));
        return { ...data, books: { ...data.books, items } };
      },
      (data) => send(path + "/order", "PUT", { book_ids: data.books.items.map((b) => b.id) }),
      "/collections?",
    );
  };
  return (
    <main id="screen-collection">
      <div className="ask one">
        <h1>
          <textarea
            rows={1}
            key={collection.name}
            aria-label={tr("Name of the collection")}
            defaultValue={collection.name}
            maxLength={100}
            onKeyDown={(e) => {
              if (e.key === "Enter") e.currentTarget.blur();
            }}
            onBlur={(e) => save("name", e.target.value.trim())}
          />
        </h1>
        <textarea
          id="one-about"
          key={collection.description}
          rows={1}
          placeholder={tr("Add a description")}
          aria-label={tr("Description")}
          maxLength={1000}
          defaultValue={collection.description}
          onBlur={(e) => save("description", e.target.value)}
        />
        <div className="actions">
          <span>{bookCount(books.items.length)}</span>
          <button type="button" className="under" onClick={() => add(true)}>
            {tr("Add books")}
          </button>
          <button type="button" className="under" aria-pressed={editing} onClick={() => edit(!editing)}>
            {editing ? tr("Done") : tr("Edit")}
          </button>
          <button
            type="button"
            className="under"
            id="one-delete"
            onClick={async () => {
              if (!confirm(tr("Delete this collection? Its books will stay in the library."))) return;
              try {
                await send(path, "DELETE");
                void refresh("/collections?");
                void navigate("/app/collections", { replace: true });
              } catch (e) {
                report(e);
              }
            }}
          >
            {tr("Delete collection")}
          </button>
        </div>
      </div>
      <ul id="held" className={"shelf wide" + (editing ? " loose" : "")}>
        {books.items.map((book, i) => (
          <li
            key={book.id}
            draggable={editing}
            onDragStart={(e) => e.dataTransfer.setData("application/museion-position", String(i))}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              const from = e.dataTransfer.getData("application/museion-position");
              if (editing && from) reorder(Number(from), i);
            }}
          >
            <Card book={book} index={i} />
            {editing && (
              <div className="tidy">
                <button
                  type="button"
                  className="step"
                  aria-label={tr("Move earlier")}
                  disabled={!i}
                  onClick={() => reorder(i, i - 1)}
                >
                  ←
                </button>
                <button
                  type="button"
                  className="step on"
                  aria-label={tr("Move later")}
                  disabled={i === books.items.length - 1}
                  onClick={() => reorder(i, i + 1)}
                >
                  →
                </button>
                <button
                  type="button"
                  className="under"
                  onClick={(e) =>
                    erase(
                      e.currentTarget.closest("li")!,
                      () => {
                        void change<Detail>(
                          path,
                          (data) => ({
                            ...data,
                            books: { ...data.books, items: data.books.items.filter((b) => b.id !== book.id) },
                          }),
                          () => send(path + "/books/" + book.id, "DELETE"),
                          "/collections?",
                        );
                      },
                      "var(--bg)",
                    )
                  }
                >
                  {tr("Remove")}
                </button>
              </div>
            )}
          </li>
        ))}
      </ul>
      {adding && (
        <Search
          close={() => add(false)}
          select={(book) => {
            add(false);
            if (books.items.some((b) => b.id === book.id)) return toast(tr("Already in this collection."));
            void change<Detail>(
              path,
              (data) => ({
                ...data,
                books: {
                  ...data.books,
                  items: [...data.books.items, { ...book, authors: book.authors ?? [] }],
                },
              }),
              () => send(path + "/books/" + book.id, "PUT"),
              "/collections?",
            );
          }}
        />
      )}
    </main>
  );
}
