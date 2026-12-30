import { useCallback, useEffect, useState } from "react";
import { RefreshCwIcon } from "lucide-react";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { apiFetch } from "~/lib/api";
import { ENGINES, type Site } from "~/lib/sites";

const ENGINE_NAMES = {
  nginx: "nginx",
  apache: "Apache",
  openlitespeed: "OpenLiteSpeed",
  frankenphp: "FrankenPHP",
};

/** Con only mostra un solo log, senza la scelta. */
export function SiteLogs({ site, only }: { site: Site; only?: string }) {
  const { domain, kind, engine } = site;
  const all = [
    ...(kind === "node" ? [{ value: "app", label: "App" }] : []),
    { value: "error", label: "Errori" },
    { value: "access", label: "Accessi" },
    ...(engine === "nginx"
      ? []
      : [{ value: "engine", label: ENGINE_NAMES[engine] }]),
  ];
  const sources = only ? all.filter((item) => item.value === only) : all;
  const [chosen, setChosen] = useState("");
  // cambiando il server web del sito una voce può sparire
  const source = sources.some((item) => item.value === chosen) ? chosen : (sources[0]?.value ?? "");
  const [logs, setLogs] = useState<string | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      const query = new URLSearchParams({ domain, tail: "500" });
      if (source !== "app") query.set("source", source);
      let text: string;
      try {
        const response = await apiFetch(
          `/api/sites/${source === "app" ? "logs" : "web-logs"}?${query.toString()}`,
        );
        const body = (await response.json()) as { logs?: string; error?: string };
        text = response.ok
          ? body.logs || "Nessuna riga."
          : `errore: ${body.error ?? response.status}`;
      } catch {
        text = "errore di rete durante la lettura dei log";
      }
      if (!signal?.aborted) setLogs(text);
    },
    [domain, source],
  );
  useEffect(() => {
    const controller = new AbortController();
    setLogs(null);
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  return (
    <Card>
      <CardHeader>
        <CardTitle>{only === "app" ? "Log dell'app" : "Log"}</CardTitle>
        <CardDescription>
          Ultime 500 righe
          {source === "engine"
            ? ` di ${ENGINES.find((item) => item.value === engine)?.label ?? engine}`
            : ""}
          .
        </CardDescription>
        <CardAction className="flex gap-2">
          {sources.length > 1 ? (
          <Select value={source} onValueChange={setChosen}>
            <SelectTrigger size="sm" aria-label="Quale log">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {sources.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          ) : null}
          <Button variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        <pre className="max-h-[60vh] min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all">
          {logs ?? "Caricamento…"}
        </pre>
      </CardContent>
    </Card>
  );
}
