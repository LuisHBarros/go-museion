import type { Schema } from "../api/client";
import { locale, serverMessage, tr } from "../i18n";
import { usePages } from "../ui/data";
import { More, State } from "../ui/parts";
import { Rooms } from "../ui/Rooms";

function roleLabel(detail: string) {
  if (detail === "sudo") return tr("Owner");
  return detail === "user" ? tr("Reader") : detail;
}
export default function History() {
  const query = usePages<Schema["AuditEntry"]>("/admin/audit?limit=60");
  return (
    <Rooms>
      <p className="tale">{tr("Changes to this library, newest first.")}</p>
      {!query.data ? (
        <State query={query} />
      ) : (
        <ol className="done-by">
          {query.data.pages
            .flatMap((p) => p.items)
            .map((entry) => (
              <li key={entry.id}>
                <p>
                  <b>{entry.actor_name}</b> · {serverMessage(entry.action.replaceAll("_", " "))}{" "}
                  <b>{entry.target_name}</b> {roleLabel(entry.detail)}
                </p>
                <small>
                  {new Date(entry.created_at).toLocaleString(locale)} · {entry.client_ip}
                </small>
              </li>
            ))}
        </ol>
      )}
      <More query={query} />
    </Rooms>
  );
}
