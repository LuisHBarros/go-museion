import { useCallback } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { tr } from "../i18n";
import { mount } from "./stage";
import "./reader.css";

export default function Reader() {
  const id = Number(useParams().id);
  const [search] = useSearchParams();
  const navigate = useNavigate();
  const goal = search.get("at");
  const root = useCallback(
    (node: HTMLElement | null) => {
      if (node)
        return mount(node, id, goal, (next) =>
          navigate(next ? `/app/books/${next}/read` : `/app/books/${id}`),
        );
    },
    [id, goal, navigate],
  );
  return (
    <main id="screen-read" key={id} ref={root}>
      <div className="rd-bar rd-top">
        <button type="button" id="read-back" title={tr("Back to the book")}>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M15 5.500 8.500 12l6.500 6.500" />
          </svg>
          <span id="read-title"></span>
        </button>
        <button
          type="button"
          className="icon"
          id="read-toc"
          aria-label={tr("Contents")}
          aria-keyshortcuts="c"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M4.300 6.300c5.200-.2 10.300-.1 15.400 0M4.300 12c3.900-.1 7.800-.1 11.700 0M4.300 17.700c4.700-.1 9.400-.1 14 0" />
          </svg>
        </button>
        <button
          type="button"
          className="icon"
          id="read-mark"
          aria-label={tr("Bookmark this page")}
          aria-pressed="false"
          aria-keyshortcuts="b"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M6.800 4.300c3.500-.2 7-.2 10.400 0 .2 5.200.2 10.300 0 15.400L12 15.600l-5.200 4.100c-.2-5.100-.2-10.200 0-15.400z" />
          </svg>
        </button>
        <button
          type="button"
          className="icon"
          id="read-full"
          aria-label={tr("Full screen")}
          aria-keyshortcuts="f"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M4.300 9.200c-.1-1.700 0-3.300.1-4.900 1.600-.1 3.200-.1 4.800 0M14.800 4.300c1.600-.1 3.200-.1 4.800 0 .1 1.600.2 3.200.1 4.900M19.700 14.800c.1 1.600 0 3.200-.1 4.800-1.600.1-3.200.1-4.800 0M9.200 19.600c-1.600.1-3.200.1-4.800 0-.1-1.600-.2-3.200-.1-4.800" />
          </svg>
        </button>
      </div>
      <div id="read-desk">
        <div id="read-lens">
          <div id="read-stage"></div>
        </div>
      </div>
      <section id="read-strip" aria-label={tr("Pages")} hidden></section>
      <button type="button" id="read-pick" hidden>
        {tr("Add a note")}
      </button>
      <p id="read-peek" aria-hidden="true" hidden></p>
      <form id="read-note" hidden>
        <textarea
          rows={3}
          maxLength={1000}
          placeholder={tr("Your note")}
          aria-label={tr("Your note")}
        ></textarea>
        <div>
          <button type="button" className="under drop">
            {tr("Remove")}
          </button>
          <button type="submit" className="under">
            {tr("Save")}
          </button>
        </div>
      </form>
      <div id="read-veil" hidden></div>
      <div className="rd-bar rd-foot">
        <output id="read-where"></output>
        <div className="rd-slide">
          <button type="button" className="icon" id="read-left" aria-label={tr("Turn to the left")}>
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M15 5.500 8.500 12l6.500 6.500" />
            </svg>
          </button>
          <div className="rd-line" id="read-line">
            <svg viewBox="0 0 240 10" preserveAspectRatio="none" aria-hidden="true">
              <path d="M2 5.400C40 3.200 78 6.800 118 5c42-1.800 80 1.900 120-.3" />
              <path
                className="inked"
                pathLength="1"
                d="M2 5.400C40 3.200 78 6.800 118 5c42-1.800 80 1.900 120-.3"
              />
            </svg>
            <span id="read-dots" aria-hidden="true"></span>
            <input type="range" id="read-slide" min="0" defaultValue="0" aria-label={tr("Page")} />
          </div>
          <button type="button" className="icon" id="read-right" aria-label={tr("Turn to the right")}>
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="m9 5.500 6.500 6.500L9 18.500" />
            </svg>
          </button>
        </div>
        <p id="read-how"></p>
        <button type="button" id="read-options" aria-expanded="false" aria-controls="read-drawer">
          <span></span>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="m5.500 15 6.500-6.500L18.500 15" />
          </svg>
        </button>
        <div id="read-drawer" hidden></div>
      </div>
      <section id="read-end" aria-label={tr("The end")} hidden>
        <h2 className="inkin">{tr("The end")}</h2>
        <ul id="read-next"></ul>
        <button type="button" className="pill">
          <span>{tr("Back to the book")}</span>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="m9 5.500 6.500 6.500L9 18.500" />
          </svg>
        </button>
        <div className="also-do">
          <button type="button" className="under" id="read-again">
            {tr("Read it again")}
          </button>
          <button type="button" className="under" id="read-close">
            {tr("Back to the last page")}
          </button>
        </div>
      </section>
      <section id="read-open" aria-label={tr("Opening the book")} hidden>
        <div className="opening-book" hidden>
          <i className="opening-paper" />
          <img alt="" />
        </div>
        <p className="opening-title"></p>
        <svg className="opening-line" viewBox="0 0 240 10" preserveAspectRatio="none" aria-hidden="true">
          <path d="M2 5.400C40 3.200 78 6.800 118 5c42-1.800 80 1.900 120-.3" />
          <path
            className="opening-ink"
            pathLength="1"
            d="M2 5.400C40 3.200 78 6.800 118 5c42-1.800 80 1.900 120-.3"
          />
        </svg>
        <output />
      </section>
      <div id="read-none" hidden>
        <p></p>
        <button type="button" className="pill">
          <span>{tr("Try again")}</span>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="m9 5.500 6.500 6.500L9 18.500" />
          </svg>
        </button>
      </div>
      <dialog id="toc" aria-labelledby="toc-title">
        <button type="button" className="close" id="toc-close" aria-label={tr("Close")}>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="m6 6 12 12M18 6 6 18" />
          </svg>
        </button>
        <h2 id="toc-title">{tr("Book map")}</h2>
        <ol id="toc-list"></ol>
      </dialog>
      <output id="read-status" />{" "}
    </main>
  );
}
