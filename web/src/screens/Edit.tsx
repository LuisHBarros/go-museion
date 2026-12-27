import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, type Schema } from "../api/client";
import { tr } from "../i18n";
import { refresh, report, send, useData } from "../ui/data";
import { formText } from "../ui/forms";
import { Cover, State } from "../ui/parts";
import { PublicationDate } from "./PublicationDate";
import "../styles/edit.css";

type Named = { id: number; name: string };
const labels = {
  authors: tr("Authors"),
  genres: tr("Genres"),
  series: tr("Series"),
  publishers: tr("Publisher"),
};
type Kind = keyof typeof labels;
async function choices(kind: Kind) {
  const items: Named[] = [];
  while (true) {
    const page = await api<{ items: Named[]; total: number }>(
      "/library/" + kind + "?limit=200&offset=" + items.length,
    );
    items.push(...page.items);
    if (!page.items.length || items.length >= page.total) return items;
  }
}
function Names({ kind, ids }: Readonly<{ kind: Kind; ids: number[] }>) {
  const path = "/library/" + kind;
  const [picked, setPicked] = useState(ids);
  const [text, setText] = useState("");
  const [creating, setCreating] = useState(false);
  const name = text.trim();
  const search = name.toLowerCase();
  const options = useQuery({ queryKey: [path], queryFn: () => choices(kind), staleTime: 300000 });
  const exact = options.data?.find((item) => item.name.toLowerCase() === search);
  const available =
    options.data?.filter((x) => !picked.includes(x.id) && x.name.toLowerCase().includes(search)) ?? [];
  const take = (item: Named) => {
    setPicked((current) => (kind === "series" || kind === "publishers" ? [item.id] : [...current, item.id]));
    setText("");
  };
  async function create() {
    if (!name || exact || creating) return;
    setCreating(true);
    try {
      const item = await send<Named>(path, "POST", { name });
      take(item);
      await refresh(path);
    } catch (e) {
      report(e);
    } finally {
      setCreating(false);
    }
  }
  return (
    <div className="f chooser">
      <label htmlFor={kind}>{labels[kind]}</label>
      <div className="box">
        {picked.map((id) => (
          <span key={id}>
            <input type="hidden" name={kind} value={id} />
            <button
              type="button"
              className="name-in"
              onClick={() => setPicked(picked.filter((i) => i !== id))}
            >
              {options.data?.find((o) => o.id === id)?.name ?? id} ×
            </button>
          </span>
        ))}
        <input
          type="text"
          value={text}
          readOnly={creating}
          placeholder={tr("Type a name")}
          id={kind}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Enter") {
              e.preventDefault();
              if (creating || !name || e.repeat) return;
              const match = exact ?? available[0];
              if (!match) void create();
              else if (!picked.includes(match.id)) take(match);
            }
            if (e.key === "Escape") setText("");
          }}
        />
      </div>
      {name && !creating && (
        <ul className="hints">
          {available.slice(0, 12).map((option) => (
            <li key={option.id}>
              <button type="button" onClick={() => take(option)}>
                {option.name}
              </button>
            </li>
          ))}
          {!exact && (
            <li>
              <button type="button" onClick={create}>
                {tr("Create “")}
                {name}”
              </button>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}
export default function Edit() {
  const { id } = useParams();
  const navigate = useNavigate();
  const path = "/library/books/" + id;
  const query = useData<Schema["Book"]>(path);
  const [error, setError] = useState("");
  const book = query.data;
  if (!book) return <State query={query} />;
  return (
    <main id="screen-edit">
      <form
        key={id}
        className="details"
        onSubmit={async (e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const payload: Schema["BookUpdate"] = {
            title: formText(data, "title").trim(),
            description: formText(data, "description"),
            isbn: formText(data, "isbn"),
            language: formText(data, "language"),
            published_at: formText(data, "published_at"),
            author_ids: data.getAll("authors").map(Number),
            genre_ids: data.getAll("genres").map(Number),
            series_id: Number(data.get("series")) || null,
            publisher_id: Number(data.get("publishers")) || null,
            series_index: Number(data.get("series_index")),
          };
          try {
            await send(path, "PUT", payload);
            await refresh("/library/books", "/me/", "/collections");
            void navigate("/app/books/" + id);
          } catch (e) {
            setError((e as Error).message);
          }
        }}
      >
        <h1>{tr("Edit the details")}</h1>
        <div className="f">
          <label>
            {tr("Title")} <input name="title" required maxLength={500} defaultValue={book.title} />
          </label>
        </div>
        <Names kind="authors" ids={book.author_ids} />
        <div className="pair">
          <Names kind="series" ids={book.series_id ? [book.series_id] : []} />
          <div className="f">
            <label>
              {tr("Number")}{" "}
              <input name="series_index" type="number" step="any" min={0} defaultValue={book.series_index} />
            </label>
          </div>
        </div>
        <Names kind="genres" ids={book.genre_ids} />
        <div className="f">
          <label>
            {tr("Description")}{" "}
            <textarea name="description" defaultValue={book.description} maxLength={10000} />
          </label>
        </div>
        <div className="pair">
          <Names kind="publishers" ids={book.publisher_id ? [book.publisher_id] : []} />
          <PublicationDate initial={book.published_at?.slice(0, 10) ?? ""} />
        </div>
        <div className="pair">
          <div className="f">
            <label>
              {tr("Language")}
              <input name="language" defaultValue={book.language} maxLength={35} />
            </label>
          </div>
          <div className="f">
            <label>
              {"ISBN"}
              <input name="isbn" defaultValue={book.isbn} maxLength={32} />
            </label>
          </div>
        </div>
        <p className="err" role="alert">
          {error}
        </p>
        <div className="after">
          <button type="submit" className="pill">
            {tr("Save")}
          </button>
          <Link className="under" to={"/app/books/" + id}>
            {tr("Cancel")}
          </Link>
          <button
            type="button"
            className="under"
            onClick={async () => {
              if (!confirm(tr("Delete this book from the library?"))) return;
              try {
                await send(path, "DELETE");
                void navigate("/app/library");
                void refresh("/library/books?", "/collections", "/me/");
              } catch (e) {
                report(e);
              }
            }}
          >
            {tr("Delete this book")}
          </button>
        </div>
      </form>
      <div className="face">
        <Cover book={book} large />
      </div>
    </main>
  );
}
