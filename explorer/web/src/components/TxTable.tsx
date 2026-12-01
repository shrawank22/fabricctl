import { Link } from "react-router-dom";
import type { Tx } from "../api/types";
import { Hash, Status, Time } from "./common";

export function TxTable({ channel, txs }: { channel: string; txs: Tx[] }) {
  return (
    <table>
      <thead>
        <tr>
          <th>Transaction</th>
          <th>Type</th>
          <th>Creator</th>
          <th>Chaincode / function</th>
          <th>Validation</th>
          <th>Time</th>
        </tr>
      </thead>
      <tbody>
        {txs.map((t) => (
          <tr key={t.id}>
            <td>
              <Link to={`/${channel}/tx/${t.id}`}>
                <Hash value={t.id} />
              </Link>
            </td>
            <td>{t.type.replace("_TRANSACTION", "")}</td>
            <td>{t.creatorMSP}</td>
            <td>{t.chaincode ? `${t.chaincode} · ${t.function ?? ""}` : "—"}</td>
            <td>
              <Status ok={t.validation === "VALID"}>{t.validation}</Status>
            </td>
            <td>
              <Time value={t.timestamp} />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
