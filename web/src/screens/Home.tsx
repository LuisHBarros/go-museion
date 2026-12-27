import { useCallback, useState } from "react";
import { Link } from "react-router";
import type { Schema } from "../api/client";
import { locale, tr } from "../i18n";
import { useData, useOwner } from "../ui/data";
import { Arrow, by, Cover, Progress, Shelf, State } from "../ui/parts";

function Rail({ items }: Readonly<{ items: Schema["ReadingItem"][] }>) {
  const books: typeof items = [];
  items.forEach((item, i) => {
    if (i % 2) books.push(item);
    else books.unshift(item);
  });
  const first = books.indexOf(items[0]);
  const [at, setAt] = useState(first);
  const item = books[at] ?? items[0];
  const path = "/app/books/" + item.book.id;
  const rail = useCallback(
    (list: HTMLUListElement | null) => {
      if (!list) return;
      const slides = Array.from(list.children) as HTMLElement[];
      const middle = (li: HTMLElement) => li.offsetLeft + li.offsetWidth / 2;
      const size = () => {
        const centre = list.scrollLeft + list.clientWidth / 2;
        let best = 0,
          near = Infinity;
        slides.forEach((li, i) => {
          const d = (middle(li) - centre) / (li.offsetWidth + 14),
            far = Math.min(1, Math.abs(d)),
            beyond = Math.max(0, Math.abs(d) - 1);
          li.style.transform =
            "translateX(" + -Math.sign(d) * beyond * 26 + "%) scale(" + (1 - 0.36 * far) + ")";
          li.style.opacity = String(1 - 0.5 * far);
          if (Math.abs(d) < near) {
            near = Math.abs(d);
            best = i;
          }
        });
        setAt(best);
      };
      list.scrollLeft = middle(slides[first]) - list.clientWidth / 2;
      size();
      list.addEventListener("scroll", size);
      window.addEventListener("resize", size);
      return () => {
        list.removeEventListener("scroll", size);
        window.removeEventListener("resize", size);
      };
    },
    [first],
  );
  return (
    <section className="now">
      <ul className="rail" ref={rail} aria-label={tr("Books you are reading")}>
        {books.map(({ book }, i) => (
          <li key={book.id}>
            <Link
              aria-label={book.title}
              to={"/app/books/" + book.id + "/read"}
              onClick={(e) => {
                if (i !== at) {
                  e.preventDefault();
                  e.currentTarget.scrollIntoView({
                    inline: "center",
                    block: "nearest",
                    behavior: matchMedia("(prefers-reduced-motion:reduce)").matches ? "instant" : "smooth",
                  });
                }
              }}
            >
              <Cover book={book} large />
            </Link>
          </li>
        ))}
      </ul>
      <div className="about" aria-live="polite">
        <h1>
          <Link to={path}>{item.book.title}</Link>
        </h1>
        <p id="now-by">{by(item.book)}</p>
        <Progress
          percent={item.percent}
          label={tr(", last opened ") + new Date(item.updated_at).toLocaleDateString(locale)}
        />
      </div>
      <Link id="now-go" className="pill" to={path + "/read"}>
        {tr("Continue reading")} <Arrow />
      </Link>
    </section>
  );
}
function EmptyReading({ total, owner }: Readonly<{ total: number; owner: boolean }>) {
  const emptyHeading = owner ? tr("Your shelves are empty") : tr("Nothing here yet");
  const emptyDetails = owner
    ? tr("Add your first comics and books. EPUB, PDF, CBZ and CBR files all work.")
    : tr("The person who runs this library has not added any books. Come back soon.");
  return (
    <section className="now bare">
      <svg width="140" height="110" viewBox="0 0 140 110" aria-hidden="true">
        <path d="M10 22Q44 17 70 36Q97 17 130 22V86Q94 81 70 97Q44 81 10 86ZM70 36V97M18 21V13Q51 12 70 36Q89 12 122 13V21M18 31Q43 28 60 40M18 42Q42 39 58 51M18 53Q37 50 49 57M80 40Q98 28 122 31M80 51Q98 39 122 42M80 62Q98 50 122 53" />
      </svg>
      <h1>{total ? tr("What will you read first?") : emptyHeading}</h1>
      <p id="now-by">
        {total
          ? tr("Open any book and it will wait for you here, on the page where you stopped.")
          : emptyDetails}
      </p>
      {(total > 0 || owner) && (
        <Link id="now-go" className="pill" to={total ? "/app/library" : "/app/admin"}>
          {total ? tr("Browse the library") : tr("Add books")}
          <Arrow />
        </Link>
      )}
    </section>
  );
}
export default function Home() {
  const owner = useOwner();
  const reading = useData<Schema["ReadingList"]>("/me/reading?status=in_progress&limit=9");
  const fresh = useData<Schema["BookList"]>("/library/books?sort=newest&limit=12");
  if (!fresh.data || !reading.data) return <State query={!fresh.data ? fresh : reading} />;
  const { items, total } = fresh.data;
  return (
    <main id="screen-home">
      {reading.data.items.length ? (
        <Rail items={reading.data.items} />
      ) : (
        <EmptyReading total={total} owner={owner} />
      )}
      {total > 0 && (
        <>
          <section className="fresh">
            <div className="say">
              <svg className="draw" viewBox="0 0 40 40" aria-hidden="true">
                <path pathLength="1" d="M8 6h7v28H8zM15 11h6v23h-6M23 13l6-2 6 21-6 2z" />
              </svg>
              <h2>{tr("New on the shelf")}</h2>
              <p>
                {total === 1
                  ? tr("One book in the library so far.")
                  : total + tr(" books in the library, newest first.")}
              </p>
            </div>
            <Shelf books={items} wide={false} exclude={reading.data.items.map((r) => r.book.id)} />
          </section>
          <div className="all">
            <Link className="pill" to="/app/library">
              {tr("See the whole library")} <Arrow />
            </Link>
          </div>
        </>
      )}
    </main>
  );
}
