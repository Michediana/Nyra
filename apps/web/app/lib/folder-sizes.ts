import { useEffect, useRef, useState } from "react";
import { apiFetch } from "~/lib/api";

/** complete false: la cartella è così grande che il server si è fermato prima. */
export type FolderSize =
  | { state: "pending" }
  | { state: "error"; error: string }
  | { state: "done"; sizeBytes: number; complete: boolean };

/** Dimensioni delle cartelle calcolate su richiesta, una alla volta per non
 * occupare il disco. Cambiando cartella si ricomincia. */
export function useFolderSizes(path: string) {
  const [sizes, setSizes] = useState<Record<string, FolderSize>>({});
  const queue = useRef<string[]>([]);
  const running = useRef<AbortController | null>(null);

  useEffect(() => {
    setSizes({});
    return () => {
      queue.current = [];
      running.current?.abort();
      running.current = null;
    };
  }, [path]);

  const work = async (controller: AbortController) => {
    for (let name = queue.current.shift(); name !== undefined; name = queue.current.shift()) {
      const folder = path === "/" ? `/${name}` : `${path}/${name}`;
      let result: FolderSize;
      try {
        const response = await apiFetch(`/api/files/size?path=${encodeURIComponent(folder)}`, {
          signal: controller.signal,
        });
        const body = (await response.json().catch(() => null)) as
          | { sizeBytes: number; complete: boolean; error?: string }
          | null;
        result =
          response.ok && body
            ? { state: "done", sizeBytes: body.sizeBytes, complete: body.complete }
            : { state: "error", error: body?.error ?? `HTTP ${response.status}` };
      } catch {
        result = { state: "error", error: "server non raggiungibile" };
      }
      if (controller.signal.aborted) return;
      const done = name;
      setSizes((previous) => ({ ...previous, [done]: result }));
    }
    running.current = null;
  };

  const calculate = (names: string[]) => {
    const added = names.filter((name) => sizes[name]?.state !== "pending");
    if (added.length === 0) return;
    queue.current.push(...added);
    setSizes((previous) => ({
      ...previous,
      ...Object.fromEntries(added.map((name) => [name, { state: "pending" } as const])),
    }));
    if (!running.current) {
      running.current = new AbortController();
      void work(running.current);
    }
  };

  return { sizes, calculate };
}
