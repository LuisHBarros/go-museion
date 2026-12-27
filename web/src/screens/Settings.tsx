import { useQuery } from "@tanstack/react-query";
import { api, type Schema } from "../api/client";
import { serverMessage, tr } from "../i18n";
import { refresh, report, send, toast, useData } from "../ui/data";
import { State } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

const fields = {
  upload_max_mb: tr("Maximum upload size in MB"),
  scan_interval_minutes: tr("Minutes between folder scans"),
  session_ttl_hours: tr("Hours per session"),
  login_max_attempts: tr("Wrong passwords allowed"),
  login_lockout_minutes: tr("Minutes locked out"),
  comic_memory_mb: tr("Memory for comics in MB"),
  cleanup_interval_hours: tr("Hours between cleanups"),
};
function useJob<T extends { state: string }>(name: string) {
  const path = "/settings/storage/" + name;
  return useQuery({
    queryKey: [path],
    queryFn: () => api<T>(path),
    refetchInterval: (query) => (query.state.data?.state === "running" ? 1000 : false),
  });
}
export default function Settings() {
  const server = useData<Schema["ServerOptions"]>("/settings/server");
  const storage = useData<Schema["StorageSettings"]>("/settings/storage");
  const move = useJob<Schema["MoveStatus"]>("migrate");
  const cleanup = useJob<Schema["CleanupStatus"]>("cleanup");
  const options = server.data,
    files = storage.data;
  const save = async (path: string, body: unknown, method = "PUT") => {
    try {
      await send("/settings/" + path, method, body);
      toast(tr("Saved."));
      void refresh("/settings", "/admin/audit", "/setup", "/auth/me");
    } catch (e) {
      report(e);
    }
  };
  if (!options || !files)
    return (
      <Rooms>
        <State query={!options ? server : storage} />
      </Rooms>
    );
  return (
    <Rooms>
      <form
        className="lines"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const payload: Record<string, FormDataEntryValue | number | null> = Object.fromEntries(data);
          for (const key of Object.keys(fields))
            payload[key] = data.get(key) === "" ? null : Number(data.get(key));
          void save("server", payload);
        }}
      >
        <p className="tale">
          {tr("The library is called")}{" "}
          <input
            aria-label={tr("Name of the library")}
            className="said"
            name="server_name"
            defaultValue={options.server_name}
            maxLength={60}
          />
          .
        </p>
        <p className="tale">
          {tr("Registration is")}{" "}
          <select
            className="said"
            aria-label={tr("Registration")}
            name="registration_mode"
            defaultValue={options.registration_mode}
          >
            <option value="open">{tr("open")}</option>
            <option value="closed">{tr("closed")}</option>
          </select>
          .
        </p>
        {Object.entries(fields).map(([key, label]) => (
          <label key={key} className="tale">
            {label}{" "}
            <input
              style={{ width: "7em" }}
              required={!["upload_max_mb", "scan_interval_minutes"].includes(key)}
              className="said"
              type="number"
              min={0}
              placeholder={tr("default")}
              name={key}
              defaultValue={options[key as keyof typeof fields] ?? ""}
            />
          </label>
        ))}
        <button type="submit" className="pill">
          {tr("Save settings")}
        </button>
      </form>
      <section className="part-of">
        <h2>{tr("Storage")}</h2>
        <p className="plainly">
          {tr("Currently using")} {files.backend_in_use}. {files.s3_error}
        </p>
        <form
          style={{ maxWidth: 440 }}
          onSubmit={(e) => {
            e.preventDefault();
            const d = new FormData(e.currentTarget);
            void save("storage", {
              active_backend: d.get("active_backend"),
              s3: {
                bucket: d.get("bucket"),
                prefix: d.get("prefix"),
                endpoint: d.get("endpoint"),
                region: d.get("region"),
                path_style: d.has("path_style"),
              },
            });
          }}
        >
          <div className="f">
            <label>
              {tr("Store new books in")}{" "}
              <select name="active_backend" defaultValue={files.active_backend}>
                <option value="local">{tr("Local storage")}</option>
                <option value="s3">S3</option>
              </select>
            </label>
          </div>
          {(["bucket", "region", "endpoint", "prefix"] as const).map((key) => (
            <div key={key} className="f">
              <label>
                S3 {tr(key)}
                <input name={key} defaultValue={files.s3[key]} />
              </label>
            </div>
          ))}
          <label>
            <input type="checkbox" name="path_style" defaultChecked={files.s3.path_style} />{" "}
            {tr("Use path-style URLs")}
          </label>
          <button type="submit" className="pill">
            {tr("Save storage")}
          </button>
        </form>
      </section>
      <section className="part-of">
        <h2>{tr("Moving books")}</h2>
        <p role="status">
          {move.error?.message || serverMessage(move.data?.state ?? "")} · {move.data?.moved} {tr("of")}{" "}
          {move.data?.total} {tr("moved.")} {move.data?.last_error}
        </p>
        {move.data?.state === "running" ? (
          <button
            type="button"
            className="under"
            onClick={() => save("storage/migrate", undefined, "DELETE")}
          >
            {tr("Cancel move")}
          </button>
        ) : (
          <div className="actions">
            {["local", "s3"].map((target) => (
              <button
                type="button"
                className="under"
                key={target}
                onClick={() => {
                  if (confirm(tr("Move books to ") + target + "?"))
                    void save("storage/migrate", { target }, "POST");
                }}
              >
                {tr("Move to")} {target}
              </button>
            ))}
          </div>
        )}
      </section>
      <section className="part-of">
        <h2>{tr("Unused files")}</h2>
        <p role="status">
          {cleanup.error?.message || serverMessage(cleanup.data?.state ?? "")} · {cleanup.data?.orphans}{" "}
          {tr("unused,")} {cleanup.data?.deleted} {tr("deleted.")} {cleanup.data?.last_error}
        </p>
        <div className="actions">
          <button
            type="button"
            className="under"
            onClick={() => save("storage/cleanup", { dry_run: true }, "POST")}
          >
            {tr("Check for unused files")}
          </button>
          {!!cleanup.data?.orphans && cleanup.data.state === "done" && cleanup.data.dry_run && (
            <button
              type="button"
              className="under"
              onClick={() => {
                if (confirm(tr("Delete unused files permanently?")))
                  void save("storage/cleanup", { dry_run: false }, "POST");
              }}
            >
              {tr("Delete unused files")}
            </button>
          )}
        </div>
      </section>
    </Rooms>
  );
}
