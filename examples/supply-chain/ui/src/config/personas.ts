import raw from "../../personas.json";

/** An identity the UI can act as: one REST API instance backed by one wallet identity. */
export interface Persona {
  id: string;
  label: string;
  msp: string;
  role: string;
  offset: number;
  public?: boolean;
}

export const personas: Persona[] = raw;

/** The persona that serves the unauthenticated public trace endpoints. */
export const publicPersona = personas.find((p) => p.public) ?? personas[0];

/** Trading partners that have pairwise private collections (see collections_config.json). */
export const tradingMSPs = ["ManufacturerMSP", "DistributorMSP", "RetailerMSP"];
