import { useCallback, useEffect, useState } from "react";
import { useRouteLoaderData } from "react-router";
import { RangePicker } from "~/components/range-picker";
import { TimeChart } from "~/components/time-chart";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { apiFetch } from "~/lib/api";
import { formatBytes, formatPercent } from "~/lib/format";
import { readJson } from "~/lib/read";
import { cn } from "~/lib/utils";
import type { clientLoader as dashboardLoader } from "./dashboard";

/** GET /api/system/history: le medie di ogni intervallo, con il massimo. */
type History = {
  step: number;
  cores: number;
  retentionDays: number;
  retentionChoices: number[];
  points: Array<{
    at: number;
    cpu: number;
    cpuMax: number;
    memory: number;
    memoryMax: number;
    load: number | null;
    loadMax: number | null;
    diskRead: number | null;
    diskWrite: number | null;
    disks: Record<string, number>;
  }>;
};

const RANGES = [
  { value: "1h", label: "1 ora", seconds: 3600 },
  { value: "24h", label: "24 ore", seconds: 86_400 },
  { value: "7d", label: "7 giorni", seconds: 7 * 86_400 },
  { value: "30d", label: "30 giorni", seconds: 30 * 86_400 },
  { value: "90d", label: "3 mesi", seconds: 90 * 86_400 },
  { value: "365d", label: "1 anno", seconds: 365 * 86_400 },
] as const;
type Range = (typeof RANGES)[number]["value"];

const REFRESH_MS = 60_000;

const daysLabel = (days: number) =>
  days === 1 ? "1 giorno" : days === 365 ? "1 anno" : `${days} giorni`;
const formatLoad = (value: number) => value.toLocaleString("it-IT", { maximumFractionDigits: 2 });
const formatSpeed = (value: number) => `${formatBytes(value)}/s`;

export default function Monitor() {
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const [range, setRange] = useState<Range>("24h");
  const [shown, setShown] = useState<{ range: Range; readAt: number; history: History } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [shorter, setShorter] = useState<number | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      const { data, error: problem } = await readJson<History>(`/api/system/history?range=${range}`, signal);
      if (signal?.aborted) return;
      setError(problem);
      if (data) setShown({ range, readAt: Date.now() / 1000, history: data });
    },
    [range],
  );
  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    const interval = setInterval(() => {
      if (!document.hidden) void load(controller.signal);
    }, REFRESH_MS);
    return () => {
      controller.abort();
      clearInterval(interval);
    };
  }, [load]);

  const keep = async (days: number) => {
    setSaving(true);
    try {
      const response = await apiFetch("/api/system/history/retention", {
        method: "PUT",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ days }),
      });
      if (response.ok) {
        await load();
      } else {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        setError(body?.error ?? `salvataggio non riuscito (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
    setSaving(false);
  };

  const history = shown?.history;
  const points = history?.points ?? [];
  const mounts = [...new Set(points.flatMap((point) => Object.keys(point.disks)))].sort();
  const common = {
    times: points.map((point) => point.at),
    step: history?.step ?? 60,
    start: shown ? shown.readAt - (RANGES.find((item) => item.value === shown.range)?.seconds ?? 0) : undefined,
    end: shown?.readAt,
  };

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker ranges={RANGES} value={range} onChange={setRange} />
        {history ? (
          <div className="flex items-center gap-2 sm:ml-auto">
            <Label htmlFor="retention" className="font-normal text-muted-foreground">
              Conserva lo storico per
            </Label>
            <Select
              value={String(history.retentionDays)}
              disabled={role !== "admin" || saving}
              onValueChange={(value) => {
                const days = Number(value);
                if (days < history.retentionDays) setShorter(days);
                else void keep(days);
              }}
            >
              <SelectTrigger id="retention" size="sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {history.retentionChoices.map((days) => (
                    <SelectItem key={days} value={String(days)}>
                      {daysLabel(days)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
        ) : null}
      </div>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
      {history ? (
        <div className={cn("grid gap-4 xl:grid-cols-2", shown.range !== range && "opacity-60")}>
          <TimeChart
            {...common}
            title="CPU"
            description={`Su ${history.cores} core`}
            max={100}
            format={formatPercent}
            series={[
              {
                name: "CPU",
                values: points.map((point) => point.cpu),
                extra: { name: "Picco", values: points.map((point) => point.cpuMax) },
              },
            ]}
          />
          <TimeChart
            {...common}
            title="RAM"
            description="Occupata, senza la cache del sistema"
            max={100}
            format={formatPercent}
            series={[
              {
                name: "RAM",
                values: points.map((point) => point.memory),
                extra: { name: "Picco", values: points.map((point) => point.memoryMax) },
              },
            ]}
          />
          <TimeChart
            {...common}
            title="Carico"
            description="Processi che lavorano o aspettano. Se resta sopra il numero di core, il server è in affanno"
            format={formatLoad}
            limit={{ name: "Core", value: history.cores }}
            empty={points.length > 0 ? "Questo sistema non misura il carico." : undefined}
            times={points.some((point) => point.load !== null) ? common.times : []}
            series={[
              {
                name: "Carico",
                values: points.map((point) => point.load),
                extra: { name: "Picco", values: points.map((point) => point.loadMax) },
              },
            ]}
          />
          <TimeChart
            {...common}
            title="Spazio su disco"
            description={mounts.length === 1 ? `Occupato su ${mounts[0]}` : "Occupato su ogni disco"}
            max={100}
            format={formatPercent}
            series={mounts.map((mount) => ({
              name: mount,
              values: points.map((point) => point.disks[mount] ?? null),
            }))}
          />
          <TimeChart
            {...common}
            title="Attività del disco"
            description="Dati letti e scritti al secondo, in media"
            binary
            format={formatSpeed}
            series={[
              { name: "Lettura", values: points.map((point) => point.diskRead) },
              { name: "Scrittura", values: points.map((point) => point.diskWrite) },
            ]}
          />
        </div>
      ) : error ? null : (
        <p className="text-sm text-muted-foreground">Leggo lo storico…</p>
      )}
      <p className="text-xs text-muted-foreground">
        Nyra legge le risorse una volta al minuto. Dopo due giorni tiene un punto ogni dieci minuti:
        anche un anno occupa pochi MB.
      </p>

      <AlertDialog open={shorter !== null} onOpenChange={(open) => !open && setShorter(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Conservare solo {daysLabel(shorter ?? 0)}?</AlertDialogTitle>
            <AlertDialogDescription>
              I dati più vecchi vengono eliminati subito e non si possono recuperare.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (shorter !== null) void keep(shorter);
              }}
            >
              Elimina i più vecchi
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
