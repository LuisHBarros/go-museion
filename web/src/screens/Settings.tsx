import { useQuery } from "@tanstack/react-query";
import { api, type Schema } from "../api/client";
import { refresh, report, send, toast, useData } from "../ui/data";
import { State } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

const fields = {
  upload_max_mb: "Maximum upload size in MB",
  scan_interval_minutes: "Minutes between folder scans",
  session_ttl_hours: "Hours per session",
  login_max_attempts: "Wrong passwords allowed",
  login_lockout_minutes: "Minutes locked out",
  comic_memory_mb: "Memory for comics in MB",
  cleanup_interval_hours: "Hours between cleanups",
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
      toast("Saved.");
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
          The library is called{" "}
          <input
            aria-label="Name of the library"
            className="said"
            name="server_name"
            defaultValue={options.server_name}
            maxLength={60}
          />
          .
        </p>
        <p className="tale">
          Registration is{" "}
          <select
            className="said"
            aria-label="Registration"
            name="registration_mode"
            defaultValue={options.registration_mode}
          >
            <option value="open">open</option>
            <option value="closed">closed</option>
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
              placeholder="default"
              name={key}
              defaultValue={options[key as keyof typeof fields] ?? ""}
            />
          </label>
        ))}
        <button type="submit" className="pill">
          Save settings
        </button>
      </form>
      <section className="part-of">
        <h2>Storage</h2>
        <p className="plainly">
          Currently using {files.backend_in_use}. {files.s3_error}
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
              Store new books in
              <select name="active_backend" defaultValue={files.active_backend}>
                <option value="local">Local storage</option>
                <option value="s3">S3</option>
              </select>
            </label>
          </div>
          {(["bucket", "region", "endpoint", "prefix"] as const).map((key) => (
            <div key={key} className="f">
              <label>
                S3 {key}
                <input name={key} defaultValue={files.s3[key]} />
              </label>
            </div>
          ))}
          <label>
            <input type="checkbox" name="path_style" defaultChecked={files.s3.path_style} /> Use path-style
            URLs
          </label>
          <button type="submit" className="pill">
            Save storage
          </button>
        </form>
      </section>
      <section className="part-of">
        <h2>Moving books</h2>
        <p role="status">
          {move.error?.message || move.data?.state} · {move.data?.moved} of {move.data?.total} moved.{" "}
          {move.data?.last_error}
        </p>
        {move.data?.state === "running" ? (
          <button
            type="button"
            className="under"
            onClick={() => save("storage/migrate", undefined, "DELETE")}
          >
            Cancel move
          </button>
        ) : (
          <div className="actions">
            {["local", "s3"].map((target) => (
              <button
                type="button"
                className="under"
                key={target}
                onClick={() => {
                  if (confirm("Move books to " + target + "?"))
                    void save("storage/migrate", { target }, "POST");
                }}
              >
                Move to {target}
              </button>
            ))}
          </div>
        )}
      </section>
      <section className="part-of">
        <h2>Unused files</h2>
        <p role="status">
          {cleanup.error?.message || cleanup.data?.state} · {cleanup.data?.orphans} unused,{" "}
          {cleanup.data?.deleted} deleted. {cleanup.data?.last_error}
        </p>
        <div className="actions">
          <button
            type="button"
            className="under"
            onClick={() => save("storage/cleanup", { dry_run: true }, "POST")}
          >
            Check for unused files
          </button>
          {!!cleanup.data?.orphans && cleanup.data.state === "done" && cleanup.data.dry_run && (
            <button
              type="button"
              className="under"
              onClick={() => {
                if (confirm("Delete unused files permanently?"))
                  void save("storage/cleanup", { dry_run: false }, "POST");
              }}
            >
              Delete unused files
            </button>
          )}
        </div>
      </section>
    </Rooms>
  );
}
