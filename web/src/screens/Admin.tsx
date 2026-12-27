import { useRef, useState } from "react";
import { Link } from "react-router";
import { api, type Schema } from "../api/client";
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
    update(job, { status: "Uploading", error: false });
    const form = new FormData();
    if (job.genre) form.append("genre_ids", job.genre);
    form.append("file", job.file);
    try {
      const { results } = await send<Schema["UploadResponse"]>("/library/books/upload", "POST", form);
      const result = results[0];
      if (!result?.book_id) throw Error(result?.error || "Could not upload this file.");
      const book = await api<Schema["Book"]>("/library/books/" + result.book_id);
      update(job, { book, status: result.error ? "Already in the library" : "Added" });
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
    const batch = Array.from(files, (file) => ({ id: ++sequence.current, file, genre, status: "Waiting" }));
    setJobs((old) => [...batch, ...old]);
    waiting.current.push(...batch);
    while (waiting.current.length && active.current < 2) void next();
  }
  return (
    <Rooms>
      <p className="tale">
        New books go in{" "}
        <select aria-label="Genre" className="said" value={genre} onChange={(e) => setGenre(e.target.value)}>
          <option value="">no particular genre</option>
          {genres.data?.items.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
        .
      </p>
      <section
        aria-label="Upload books"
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
        <h2>Drop books here</h2>
        <p>
          EPUB, PDF, CBZ and CBR
          {options.data && ", up to " + options.data.upload_max_mb_effective + " MB each"}.
        </p>
        <button type="button" className="pill" onClick={() => picker.current?.click()}>
          Choose files
        </button>
        <input
          hidden
          ref={picker}
          type="file"
          multiple
          accept=".cbz,.cbr,.epub,.pdf"
          aria-label="Files to add"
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
                  Edit the details
                </Link>
              </>
            ) : (
              <>
                <span className={"coming-in " + (job.error ? "refused" : "filling")}>
                  <i style={{ height: job.status === "Uploading" ? "50%" : "0" }} />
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
                    Try again
                  </button>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      <section className="part-of two">
        <div>
          <h2>Folders on the server</h2>
          <p role="status" className="plainly">
            {scan || "Look for new books in the library folders."}
          </p>
          <button
            type="button"
            disabled={scan === "Looking…"}
            className="under"
            onClick={async () => {
              setScan("Looking…");
              try {
                const r = await send<Schema["ScanResult"]>("/library/scan", "POST");
                setScan(r.added + " added, " + r.skipped + " already here, " + r.failed + " failed.");
                void refresh("/library/books?");
              } catch (e) {
                setScan((e as Error).message);
              }
            }}
          >
            Look now
          </button>
        </div>
        <div>
          <h2>Missing covers</h2>
          <p className="plainly">Some files keep no cover, or one that couldn’t be read.</p>
          <button
            type="button"
            className="under"
            onClick={() =>
              send<Schema["RetriedCovers"]>("/library/covers/retry", "POST")
                .then((r) => toast(r.queued + " covers queued."))
                .catch(report)
            }
          >
            Try them again
          </button>
        </div>
      </section>
    </Rooms>
  );
}
