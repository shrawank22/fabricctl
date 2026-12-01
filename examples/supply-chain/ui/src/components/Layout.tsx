import { NavLink, Outlet } from "react-router-dom";
import { personas } from "../config/personas";
import { usePersona } from "../context/PersonaContext";
import { EventFeed } from "../features/events/EventFeed";

/** Header with navigation and the identity switcher; live event feed on the side. */
export function Layout() {
  const { persona, setPersona } = usePersona();
  const nav = (to: string, label: string) => (
    <NavLink to={to} end={to === "/"} className={({ isActive }) => (isActive ? "active" : "")}>
      {label}
    </NavLink>
  );
  return (
    <div className="app">
      <header>
        <strong>Supply Chain Traceability</strong>
        <nav>
          {nav("/", "My batches")}
          {nav("/batches/new", "Produce")}
          {nav("/batches/merge", "Merge")}
          {nav("/recalls", "Recalls")}
          {nav("/trace", "Public trace")}
        </nav>
        <label className="persona">
          Acting as
          <select value={persona.id} onChange={(e) => setPersona(e.target.value)}>
            {personas.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
          <span className="muted">
            {persona.msp} · role={persona.role}
          </span>
        </label>
      </header>
      <div className="body">
        <main>
          <Outlet />
        </main>
        <aside>
          <EventFeed />
        </aside>
      </div>
    </div>
  );
}
