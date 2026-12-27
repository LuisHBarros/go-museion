import { useQuery } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router";
import { logout, meQuery } from "../api/client";
import { tr } from "../i18n";
import { report } from "../ui/data";
import { Language } from "../ui/Language";
import { Lens, Search } from "../ui/parts";
import "../styles/shell.css";

export default function Shell() {
  const { data: user } = useQuery(meQuery);
  const [menu, setMenu] = useState(false);
  const [search, setSearch] = useState(false);
  const [message, setMessage] = useState("");
  const tools = useRef<HTMLDivElement>(null);
  const { pathname } = useLocation();
  const reading = pathname.endsWith("/read");
  const shell = useCallback(
    (node: HTMLDivElement | null) => {
      if (!node) return;
      const key = (e: KeyboardEvent) => {
        if (e.key === "Escape") setMenu(false);
        if (
          e.key !== "/" ||
          reading ||
          e.metaKey ||
          e.ctrlKey ||
          document.querySelector("dialog[open]") ||
          (e.target as HTMLElement).closest("input,textarea,select,[contenteditable]")
        )
          return;
        e.preventDefault();
        const q = document.getElementById("lib-q");
        if (q) q.focus();
        else setSearch(true);
      };
      const dismiss = (e: Event) => {
        if (!tools.current?.contains(e.target as Node)) setMenu(false);
      };
      let timer: number;
      const notify = (e: Event) => {
        setMessage((e as CustomEvent<string>).detail);
        clearTimeout(timer);
        timer = window.setTimeout(() => setMessage(""), 5000);
      };
      window.addEventListener("keydown", key);
      window.addEventListener("pointerdown", dismiss);
      window.addEventListener("toast", notify);
      return () => {
        window.removeEventListener("keydown", key);
        window.removeEventListener("pointerdown", dismiss);
        window.removeEventListener("toast", notify);
        clearTimeout(timer);
      };
    },
    [reading],
  );
  const resetNavigation = useCallback(
    (node: HTMLSpanElement | null) => {
      if (!node || !pathname) return;
      setMenu(false);
      setSearch(false);
      window.scrollTo(0, 0);
    },
    [pathname],
  );
  return (
    <div id="inside" ref={shell}>
      <span hidden ref={resetNavigation} />
      {!reading && (
        <header className="bar">
          <Link className="brand" to="/app/">
            {user?.server_name || "Museion"}
          </Link>
          <nav aria-label={tr("Main")}>
            <NavLink end to="/app/">
              {tr("Home")}
            </NavLink>
            <NavLink to="/app/library" onPointerEnter={() => import("./Library")}>
              {tr("Library")}
            </NavLink>
            <NavLink to="/app/collections" onPointerEnter={() => import("./Collections")}>
              {tr("Collections")}
            </NavLink>
          </nav>
          <div className="tools" ref={tools}>
            <button
              type="button"
              className="icon"
              aria-label={tr("Search the library")}
              aria-keyshortcuts="/"
              onClick={() => {
                setMenu(false);
                setSearch(true);
              }}
            >
              <Lens />
            </button>
            <button
              type="button"
              className="who"
              aria-expanded={menu}
              aria-controls="menu"
              onClick={() => setMenu(!menu)}
            >
              {user?.username}
            </button>
            {menu && (
              <div id="menu">
                <Language />
                <Link to="/app/account">{tr("Account")}</Link>
                {user?.role === "sudo" && <Link to="/app/admin">{tr("Manage the library")}</Link>}
                <button type="button" onClick={() => logout().catch(report)}>
                  {tr("Sign out")}
                </button>
              </div>
            )}
          </div>
        </header>
      )}
      <Outlet />
      {search && <Search close={() => setSearch(false)} />}
      <output id="toast">{message}</output>
    </div>
  );
}
