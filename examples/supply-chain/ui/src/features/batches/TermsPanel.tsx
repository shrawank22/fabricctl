import { useState } from "react";
import type { Terms } from "../../api/types";
import { Field, Notice } from "../../components/ui";
import { tradingMSPs } from "../../config/personas";
import { usePersona } from "../../context/PersonaContext";
import { useAction } from "../../hooks/useAction";

/** Reads private terms between two orgs. Fabric refuses the read unless the acting org is one
 *  of the two trading partners (memberOnlyRead collections). */
export function TermsPanel({ batchId }: { batchId: string }) {
  const { api, persona } = usePersona();
  const action = useAction();
  const [a, setA] = useState(tradingMSPs[0]);
  const [b, setB] = useState(tradingMSPs[1]);
  const [terms, setTerms] = useState<Terms | null>(null);
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        setTerms(null);
        void action.run(async () => setTerms(await api.terms(batchId, a, b)), "");
      }}
    >
      {[a, b].map((v, i) => (
        <Field key={i} label={i === 0 ? "Between" : "and"}>
          <select value={v} onChange={(e) => (i === 0 ? setA : setB)(e.target.value)}>
            {tradingMSPs.map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </Field>
      ))}
      <button disabled={action.busy}>Read price as {persona.msp}</button>
      {terms && (
        <p className="notice ok">
          {terms.price} {terms.currency} {terms.note}
        </p>
      )}
      {action.error && <Notice state={action} />}
    </form>
  );
}
