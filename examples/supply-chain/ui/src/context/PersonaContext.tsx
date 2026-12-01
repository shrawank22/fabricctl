import { createContext, useContext, useMemo, useState, type ReactNode } from "react";
import { createApi, type Api } from "../api/client";
import { personas, type Persona } from "../config/personas";

interface PersonaState {
  persona: Persona;
  api: Api;
  setPersona: (id: string) => void;
}

const Ctx = createContext<PersonaState | null>(null);
const KEY = "supply-chain-ui.persona";

/** Holds the identity the user is acting as (remembered across reloads). */
export function PersonaProvider({ children }: { children: ReactNode }) {
  const [id, setId] = useState(() => localStorage.getItem(KEY) ?? personas[0].id);
  const persona = personas.find((p) => p.id === id) ?? personas[0];
  const value = useMemo<PersonaState>(
    () => ({
      persona,
      api: createApi(persona),
      setPersona: (next) => {
        localStorage.setItem(KEY, next);
        setId(next);
      },
    }),
    [persona],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function usePersona(): PersonaState {
  const v = useContext(Ctx);
  if (!v) throw new Error("usePersona outside PersonaProvider");
  return v;
}
