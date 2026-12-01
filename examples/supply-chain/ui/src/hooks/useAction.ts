import { useState } from "react";

export interface ActionState {
  busy: boolean;
  error?: string;
  done?: string;
}

/** Runs a mutation, tracking progress and surfacing the chaincode's error message. */
export function useAction() {
  const [state, setState] = useState<ActionState>({ busy: false });
  const run = async (fn: () => Promise<unknown>, success: string, after?: () => void) => {
    setState({ busy: true });
    try {
      await fn();
      setState({ busy: false, done: success });
      after?.();
    } catch (e) {
      setState({ busy: false, error: (e as Error).message });
    }
  };
  return { ...state, run, reset: () => setState({ busy: false }) };
}
