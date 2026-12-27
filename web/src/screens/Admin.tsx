import { useRef, useState } from "react";
import { Link } from "react-router";
import { api, type Schema } from "../api/client";
import { tr } from "../i18n";
import { refresh, report, send, toast, useData } from "../ui/data";
import { Fan } from "../ui/Fan";
import { Card } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

type Job = { id: number; file: File; genre: string; status: string; book?: Schema["Book"]; error?: boolean };
export default function Admin() {
  const options = useData<Schema["ServerOptions"]>("/settings/server");
  const genres = useData<Schema["GenreList"]>("/library/genres?limit=200");
  const picker = useRef<HTMLInputElement>(null);
  const [genre, setGenre] = useState("");
  const [jobs, setJobs] = useState<Job[]>([]);
  const [over, setOver] = useState(false);
  const [scan, setScan] = useState("");
  const waiting = useRef<Job[]>([]);
  const active = useRef(0);
  const sequence = useRef(0);
  const update = (job: Job, patch: Partial<Job>) =>
    setJobs((all) => all.map((x) => (x.file === job.file ? { ...x, ...patch } : x)));
  async function next() {
    const job = waiting.current.shift();
    if (!job) return;
    active.current++;
    update(job, { status: tr("Uploading"), error: false });
    const form = new FormData();
    if (job.genre) form.append("genre_ids", job.genre);
    form.append("file", job.file);
    try {
      const { results } = await send<Schema["UploadResponse"]>("/library/books/upload", "POST", form);
      const result = results[0];
      if (!result?.book_id) throw Error(result?.error || tr("Could not upload this file."));
      const book = await api<Schema["Book"]>("/library/books/" + result.book_id);
      update(job, { book, status: result.error ? tr("Already in the library") : tr("Added") });
      void refresh(
        "/library/books?",
        "/library/authors",
        "/library/genres",
        "/library/series",
        "/library/publishers",
      );
    } catch (error) {
      update(job, { error: true, status: (error as Error).message });
    } finally {
      active.current--;
      void next();
    }
  }
  function add(files: FileList) {
    const batch = Array.from(files, (file) => ({
      id: ++sequence.current,
      file,
      genre,
      status: tr("Waiting"),
    }));
    setJobs((old) => [...batch, ...old]);
    waiting.current.push(...batch);
    while (waiting.current.length && active.current < 2) void next();
  }
  return (
    <Rooms>
      <p className="tale">
        {tr("New books go in")}{" "}
        <select
          aria-label={tr("Genre")}
          className="said"
          value={genre}
          onChange={(e) => setGenre(e.target.value)}
        >
          <option value="">{tr("no particular genre")}</option>
          {genres.data?.items.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
        .
      </p>
      <section
        aria-label={tr("Upload books")}
        className={over ? "land open" : "land"}
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          add(e.dataTransfer.files);
        }}
      >
        <Fan />
        <h2>{tr("Drop books here")}</h2>
        <p>
          {tr("EPUB, PDF, CBZ and CBR")}{" "}
          {options.data && tr(", up to ") + options.data.upload_max_mb_effective + tr(" MB each")}.
        </p>
        <button type="button" className="pill" onClick={() => picker.current?.click()}>
          {tr("Choose files")}
        </button>
        <input
          hidden
          ref={picker}
          type="file"
          multiple
          accept=".cbz,.cbr,.epub,.pdf"
          aria-label={tr("Files to add")}
          onChange={(e) => {
            if (e.target.files) add(e.target.files);
            e.target.value = "";
          }}
        />
      </section>
      <ul className="shelf wide arrivals" aria-live="polite">
        {jobs.map((job) => (
          <li key={job.id}>
            {job.book ? (
              <>
                <Card book={job.book} fly={false} />
                <small>{job.status}</small>
                <Link className="under" to={"/app/books/" + job.book.id + "/edit"}>
                  {tr("Edit the details")}
                </Link>
              </>
            ) : (
              <>
                <span className={"coming-in " + (job.error ? "refused" : "filling")}>
                  <i style={{ height: job.status === tr("Uploading") ? "50%" : "0" }} />
                  <span>{job.file.name}</span>
                </span>
                <span className="about-book">{job.status}</span>
                {job.error && (
                  <button
                    type="button"
                    className="under"
                    onClick={() => {
                      waiting.current.push(job);
                      if (active.current < 2) void next();
                    }}
                  >
                    {tr("Try again")}
                  </button>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      <section className="part-of two">
        <div>
          <h2>{tr("Folders on the server")}</h2>
          <p role="status" className="plainly">
            {scan || tr("Look for new books in the library folders.")}
          </p>
          <button
            type="button"
            disabled={scan === tr("Looking…")}
            className="under"
            onClick={async () => {
              setScan(tr("Looking…"));
              try {
                const r = await send<Schema["ScanResult"]>("/library/scan", "POST");
                setScan(
                  r.added + tr(" added, ") + r.skipped + tr(" already here, ") + r.failed + tr(" failed."),
                );
                void refresh("/library/books?");
              } catch (e) {
                setScan((e as Error).message);
              }
            }}
          >
            {tr("Look now")}
          </button>
        </div>
        <div>
          <h2>{tr("Missing covers")}</h2>
          <p className="plainly">{tr("Some files keep no cover, or one that couldn’t be read.")}</p>
          <button
            type="button"
            className="under"
            onClick={() =>
              send<Schema["RetriedCovers"]>("/library/covers/retry", "POST")
                .then((r) => toast(r.queued + tr(" covers queued.")))
                .catch(report)
            }
          >
            {tr("Try them again")}
          </button>
        </div>
      </section>
    </Rooms>
  );
}
