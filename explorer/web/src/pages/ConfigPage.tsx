import { useParams } from "react-router-dom";
import { api } from "../api/client";
import { Card, Loading } from "../components/common";
import { ConfigView } from "../components/ConfigView";
import { useApi } from "../hooks/useApi";

export function ConfigPage() {
  const { channel = "" } = useParams();
  const config = useApi(() => api.config(channel), [channel]);
  return (
    <Card title="Channel configuration">
      <Loading {...config} />
      {config.data && <ConfigView config={config.data} />}
    </Card>
  );
}
