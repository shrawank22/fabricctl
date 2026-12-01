import { NavLink, Outlet, useNavigate, useParams } from "react-router-dom";
import { api } from "../api/client";
import { useApi } from "../hooks/useApi";

/** Page frame: header with channel switcher and navigation. */
export function Layout() {
  const { channel = "" } = useParams();
  const navigate = useNavigate();
  const channels = useApi(() => api.channels(), []);
  const link = (to: string, label: string) => (
    <NavLink to={`/${channel}${to}`} end={to === ""} className={({ isActive }) => (isActive ? "active" : "")}>
      {label}
    </NavLink>
  );
  return (
    <div className="app">
      <header>
        <strong>Fabric Explorer</strong>
        <select value={channel} onChange={(e) => navigate(`/${e.target.value}`)} aria-label="channel">
          {(channels.data ?? []).map((c) => (
            <option key={c.channel} value={c.channel}>
              {c.channel}
            </option>
          ))}
        </select>
        <nav>
          {link("", "Dashboard")}
          {link("/blocks", "Blocks")}
          {link("/chaincodes", "Chaincodes")}
          {link("/config", "Configuration")}
        </nav>
      </header>
      <main>
        <Outlet />
      </main>
    </div>
  );
}
