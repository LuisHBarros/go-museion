import type { ReactNode } from "react";
import { NavLink } from "react-router";
import "../styles/admin.css";
export function Rooms({ children }: { children: ReactNode }) {
  return (
    <main id="screen-admin">
      <h1 className="only-read">Manage the library</h1>
      <nav className="ask rooms" aria-label="Manage the library">
        Manage{" "}
        <NavLink end to="/app/admin">
          books
        </NavLink>
        , <NavLink to="/app/admin/people">people</NavLink>,{" "}
        <NavLink to="/app/admin/settings">settings</NavLink> or{" "}
        <NavLink to="/app/admin/history">history</NavLink>.
      </nav>
      {children}
    </main>
  );
}
