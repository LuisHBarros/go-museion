import { tr } from "../i18n";
export function Parts() {
  return (
    <>
      <section className="part">
        <div className="say">
          <svg className="draw" viewBox="0 0 40 40" aria-hidden="true">
            <path
              pathLength="1"
              d="M20 11.500C16 7.800 10 7.400 4.300 8.600c-.4 7.200-.2 14.300.2 21.700 5.600-1.200 11.500-.6 15.600 2.500M20 11.500c4.200-3.900 10.300-4.200 15.800-2.800.3 7 .1 14.200-.3 21.500-5.700-1.100-11.300-.4-15.400 2.600.2-7 .1-14.300-.1-21.300z"
            />
          </svg>
          <h2 className="ink">{tr("Comics and novels, together")}</h2>
          <p className="ink">
            {tr("Open CBZ, CBR, EPUB and PDF files right in the browser. There is nothing to install.")}
          </p>
        </div>
        <figure>
          <img
            src="/part-0.jpg"
            width="1200"
            height="1600"
            alt={tr(
              "A tablet on a wooden table in morning light, open on a comic page with a ship, a submarine and a giant squid",
            )}
          />
          <figcaption className="ink">{tr("Comics fill the screen, one page at a time.")}</figcaption>
        </figure>
      </section>

      <section className="part">
        <div className="say">
          <svg className="draw" viewBox="0 0 40 40" aria-hidden="true">
            <path
              pathLength="1"
              d="M11.300 5.200c5.800-.5 11.800-.4 17.600.1.300 9.700.2 19.400-.2 29.300-2.900-2.600-5.700-5.300-8.500-8.300-3 2.800-5.900 5.600-9 8.100-.3-9.700-.2-19.500.1-29.200z"
            />
          </svg>
          <h2 className="ink">{tr("Stop here, carry on there")}</h2>
          <p className="ink">
            {tr("Museion remembers your page in every book. Start on a tablet and finish on your phone.")}
          </p>
        </div>
        <figure>
          <img
            src="/part-1.jpg"
            width="1200"
            height="1600"
            loading="lazy"
            alt={tr("A phone resting on a red book, open on page 112 of a novel, 42 percent read")}
          />
          <figcaption className="ink">
            {tr("Page 112 of Twenty Thousand Leagues Under the Sea, just where you left it.")}
          </figcaption>
        </figure>
      </section>

      <section className="part">
        <div className="say">
          <svg className="draw" viewBox="0 0 40 40" aria-hidden="true">
            <path
              pathLength="1"
              d="M4.500 19.300C9.700 15 14.800 10.700 19.900 5.900c5.200 4.500 10.400 8.900 15.700 13.200M9 16.200c-.3 6 -.2 12 .1 18.100 7.300.3 14.600.3 21.900-.1.300-6 .3-12-.1-18M16.800 34c-.2-3.700-.2-7.400.1-11.200 2.200-.2 4.400-.2 6.500 0 .2 3.700.2 7.400-.1 11.100"
            />
          </svg>
          <h2 className="ink">{tr("Nobody in between")}</h2>
          <p className="ink">
            {tr(
              "This library runs on its owner’s own server. The books stay there, and so does what you read.",
            )}
          </p>
        </div>
        <figure>
          <img
            src="/part-2.jpg"
            width="1200"
            height="1600"
            loading="lazy"
            alt={tr("A small black server on a shelf beside a row of books, with window light on the wall")}
          />
          <figcaption className="ink">{tr("A small machine is enough.")}</figcaption>
        </figure>
      </section>
    </>
  );
}
