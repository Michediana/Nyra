import { useEffect, useState } from "react";
import { readJson } from "~/lib/read";

/** Ripete la lettura finché la scheda è aperta e visibile. */
export function usePolled<T>(path: string, every: number) {
  const [state, setState] = useState<{ path: string; readAt: number; data: T } | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let missed = false;
    // la successiva parte solo dopo la risposta: un server lento non si riempie di richieste
    const next = async (first = false) => {
      missed = document.hidden && !first;
      if (!missed) {
        const { data, error: problem } = await readJson<T>(path, controller.signal);
        if (controller.signal.aborted) return;
        setError(problem);
        if (data) setState({ path, readAt: Date.now() / 1000, data });
      }
      timer = setTimeout(() => void next(), every);
    };
    void next(true);
    const back = () => {
      if (document.hidden || !missed) return;
      clearTimeout(timer);
      void next();
    };
    document.addEventListener("visibilitychange", back);
    return () => {
      document.removeEventListener("visibilitychange", back);
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, every]);
  return { state, error };
}
