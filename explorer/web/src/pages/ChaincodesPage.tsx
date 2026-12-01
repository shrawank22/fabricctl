import { useParams } from "react-router-dom";
import { api } from "../api/client";
import { Card, Loading } from "../components/common";
import { useApi } from "../hooks/useApi";

export function ChaincodesPage() {
  const { channel = "" } = useParams();
  const cc = useApi(() => api.chaincodes(channel), [channel]);
  return (
    <Card title="Committed chaincodes">
      <Loading {...cc} />
      <table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Version</th>
            <th>Sequence</th>
            <th>Private data collections</th>
            <th>Init required</th>
          </tr>
        </thead>
        <tbody>
          {(cc.data ?? []).map((c) => (
            <tr key={c.name}>
              <td>{c.name}</td>
              <td>{c.version}</td>
              <td>{c.sequence}</td>
              <td>{c.collections}</td>
              <td>{c.initRequired ? "yes" : "no"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}
