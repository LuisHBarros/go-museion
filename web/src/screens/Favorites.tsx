import type { Schema } from "../api/client";
import { refresh, report, send, usePages } from "../ui/data";
import { Card, More, State } from "../ui/parts";
import "../styles/collections.css";
export default function Favorites() {
  const query = usePages<Schema["BookSummary"]>("/me/favorites?limit=60");
  if (!query.data) return <State query={query} />;
  return (
    <main id="screen-collection">
      <div className="ask gather">
        <h1>Favorites</h1>
        <p>Books you gave a heart to.</p>
      </div>
      <ul className="shelf wide">
        {query.data.pages
          .flatMap((page) => page.items)
          .map((book, i) => (
            <li key={book.id}>
              <Card book={book} index={i} />
              <button
                type="button"
                className="under"
                onClick={() =>
                  send("/library/books/" + book.id + "/favorite", "DELETE")
                    .then(() => refresh("/me/favorites"))
                    .catch(report)
                }
              >
                Remove
              </button>
            </li>
          ))}
      </ul>
      <More query={query} />
    </main>
  );
}
