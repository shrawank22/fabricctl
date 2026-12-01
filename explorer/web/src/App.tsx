import { Navigate, Route, Routes } from "react-router-dom";
import { api } from "./api/client";
import { Layout } from "./components/Layout";
import { useApi } from "./hooks/useApi";
import { BlockPage } from "./pages/BlockPage";
import { BlocksPage } from "./pages/BlocksPage";
import { ChaincodesPage } from "./pages/ChaincodesPage";
import { ConfigPage } from "./pages/ConfigPage";
import { Dashboard } from "./pages/Dashboard";
import { TxPage } from "./pages/TxPage";

/** Redirects / to the first channel served by the explorer. */
function Home() {
  const channels = useApi(() => api.channels(), []);
  if (channels.error) return <p className="error">{channels.error}</p>;
  const first = channels.data?.[0]?.channel;
  return first ? <Navigate to={`/${first}`} replace /> : <p className="muted">Loading channels…</p>;
}

export function App() {
  return (
    <Routes>
      <Route path="/" element={<Home />} />
      <Route path="/:channel" element={<Layout />}>
        <Route index element={<Dashboard />} />
        <Route path="blocks" element={<BlocksPage />} />
        <Route path="blocks/:n" element={<BlockPage />} />
        <Route path="tx/:id" element={<TxPage />} />
        <Route path="chaincodes" element={<ChaincodesPage />} />
        <Route path="config" element={<ConfigPage />} />
      </Route>
    </Routes>
  );
}
