import type { ReactNode } from "react";
import { NavLink } from "react-router";
import { tr } from "../i18n";
import "../styles/admin.css";
export function Rooms({ children }: Readonly<{ children: ReactNode }>) {
  return (
    <main id="screen-admin">
      <h1 className="only-read">{tr("Manage the library")}</h1>
      <nav className="ask rooms" aria-label={tr("Manage the library")}>
        {tr("Manage")}{" "}
        <NavLink end to="/app/admin">
          {tr("books")}
        </NavLink>
        , <NavLink to="/app/admin/people">{tr("people")}</NavLink>,{" "}
        <NavLink to="/app/admin/settings">{tr("settings")}</NavLink> {tr("or")}{" "}
        <NavLink to="/app/admin/history">{tr("history")}</NavLink>.
      </nav>
      {children}
    </main>
  );
}
