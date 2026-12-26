import { useEffect, useState } from "react";
import { Link, useRevalidator } from "react-router";
import {
  ActivityIcon,
  CpuIcon,
  DatabaseIcon,
  GaugeIcon,
  HardDriveIcon,
  MemoryStickIcon,
  RefreshCwIcon,
  ServerIcon,
} from "lucide-react";
import { ProcessesDialog } from "~/components/processes-dialog";
import { Badge } from "~/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { apiFetch } from "~/lib/api";
import { formatBytes, formatPercent } from "~/lib/format";
import { stackNotices, supportNotice, useDashboardContext } from "~/lib/stack";
import { cn } from "~/lib/utils";
import type { Route } from "./+types/home";

type SystemMetrics = {
  hostname: string;
  platform: string;
  uptimeSeconds: number;
  loadAverage: { one: number; five: number; fifteen: number };
  cpu: { usagePercent: number; cores: number; model: string };
  memory: { totalBytes: number; freeBytes: number; usedBytes: number; usedPercent: number };
  disks: Array<{
    filesystem: string;
    mountpoint: string;
    totalBytes: number;
    usedBytes: number;
    availableBytes: number;
    usedPercent: number;
  }>;
};

export async function clientLoader() {
  let serverOnline = false;
  let metrics: SystemMetrics | null = null;
  try {
    const response = await apiFetch("/api/system/metrics");
    serverOnline = response.status < 500;
    if (response.ok) {
      metrics = (await response.json()) as SystemMetrics;
    }
  } catch {
    // server irraggiungibile: la dashboard mostra i dati come non disponibili
  }
  return { serverOnline, metrics };
}

function formatUptime(seconds: number): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}g ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

/**
 * Barra d'uso: il riempimento porta la severità, la traccia resta uno step
 * più chiaro della stessa tinta così lo stato si legge su tutta la barra.
 */
function UsageMeter({
  percent,
  criticalWhenLow = false,
}: {
  percent: number;
  /** Per barre che mostrano spazio/risorse libere: l'allarme scatta quando il valore è basso. */
  criticalWhenLow?: boolean;
}) {
  const clamped = Math.min(100, Math.max(0, percent));
  const risk = criticalWhenLow ? 100 - clamped : clamped;
  const severity = risk >= 90 ? "danger" : risk >= 75 ? "warning" : "ok";
  return (
    <div
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(clamped)}
      className={cn(
        "h-2 w-full rounded-full",
        severity === "danger" && "bg-red-600/20",
        severity === "warning" && "bg-amber-500/20",
        severity === "ok" && "bg-primary/15",
      )}
    >
      <div
        className={cn(
          "h-full rounded-full",
          severity === "danger" && "bg-red-600 shadow-[0_0_12px_-2px] shadow-red-600/70",
          severity === "warning" && "bg-amber-500 shadow-[0_0_12px_-2px] shadow-amber-500/70",
          severity === "ok" && "brand-gradient shadow-glow",
        )}
        style={{ width: `${clamped}%` }}
      />
    </div>
  );
}

function formatLoad(load: number): string {
  return load.toLocaleString("it-IT", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

/** Card interamente cliccabile: il bottone nel titolo si estende su tutta l'area. */
const CLICKABLE_CARD =
  "relative transition-colors hover:bg-muted/50 has-focus-visible:ring-2 has-focus-visible:ring-ring";
const CARD_BUTTON = "cursor-pointer outline-none after:absolute after:inset-0";

export default function Home({ loaderData }: Route.ComponentProps) {
  const { serverOnline, metrics } = loaderData;
  const notices = stackNotices(useDashboardContext().stack);
  const revalidator = useRevalidator();
  const [processSort, setProcessSort] = useState<"cpuPercent" | "memoryBytes" | null>(null);

  // Aggiorna le metriche ogni secondo finché la pagina è visibile.
  useEffect(() => {
    const interval = setInterval(() => {
      if (!document.hidden && revalidator.state === "idle") {
        revalidator.revalidate();
      }
    }, 1_000);
    return () => clearInterval(interval);
  }, [revalidator]);

  return (
    <div className="flex flex-1 flex-col gap-6">
      {notices.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <RefreshCwIcon className="size-4" />
              <Link to="/apps" className="hover:underline">
                App da controllare
              </Link>
              <Badge className="ml-auto">{notices.length}</Badge>
            </CardTitle>
            <CardDescription>Si aggiornano dall&apos;App Store</CardDescription>
          </CardHeader>
          <CardContent>
            <ul className="flex flex-col gap-1 text-sm">
              {notices.map((instance) => (
                <li key={instance.id}>
                  <span className="font-medium">{instance.name}</span>{" "}
                  <span className="text-muted-foreground">
                    {[
                      instance.update
                        ? `${instance.version} → ${instance.update}`
                        : instance.version,
                      supportNotice(instance),
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      ) : null}
      <section className="flex flex-col gap-4">
        <div className="flex items-baseline gap-2">
          <h2 className="font-heading text-sm font-medium">Stato del server</h2>
          {metrics && (
            <span className="text-xs text-muted-foreground">
              {metrics.hostname} · attivo da {formatUptime(metrics.uptimeSeconds)}
            </span>
          )}
        </div>
        {metrics ? (
          <div className="grid auto-rows-min gap-4 md:grid-cols-2 l:grid-cols-3 xl:grid-cols-4">
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <GaugeIcon className="size-4" />
                  Carico di sistema
                </CardTitle>
                <CardDescription>Media su 1 / 5 / 15 minuti · {metrics.cpu.cores} core</CardDescription>
              </CardHeader>
              <CardContent className="grid grid-cols-3 gap-2">
                {(
                  [
                    ["1 min", metrics.loadAverage.one],
                    ["5 min", metrics.loadAverage.five],
                    ["15 min", metrics.loadAverage.fifteen],
                  ] as const
                ).map(([label, value]) => (
                  <div key={label} className="flex flex-col gap-1">
                    <span className="text-xs text-muted-foreground">{label}</span>
                    <span className="text-xl font-semibold">{formatLoad(value)}</span>
                  </div>
                ))}
              </CardContent>
            </Card>
            <Card className={CLICKABLE_CARD}>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <CpuIcon className="size-4" />
                  <button
                    type="button"
                    className={CARD_BUTTON}
                    aria-label="CPU: mostra i processi"
                    aria-haspopup="dialog"
                    onClick={() => setProcessSort("cpuPercent")}
                  >
                    CPU
                  </button>
                </CardTitle>
                <CardDescription className="truncate" title={metrics.cpu.model}>
                  {metrics.cpu.model} · {metrics.cpu.cores} core
                </CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                <span className="text-xl font-semibold">
                  {formatPercent(metrics.cpu.usagePercent)}
                </span>
                <UsageMeter percent={metrics.cpu.usagePercent} />
              </CardContent>
            </Card>
            <Card className={CLICKABLE_CARD}>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <MemoryStickIcon className="size-4" />
                  <button
                    type="button"
                    className={CARD_BUTTON}
                    aria-label="RAM: mostra i processi"
                    aria-haspopup="dialog"
                    onClick={() => setProcessSort("memoryBytes")}
                  >
                    RAM
                  </button>
                </CardTitle>
                <CardDescription>
                  {formatBytes(metrics.memory.usedBytes)} usati su{" "}
                  {formatBytes(metrics.memory.totalBytes)}
                </CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                <span className="text-xl font-semibold">
                  {formatPercent(metrics.memory.usedPercent)}
                </span>
                <UsageMeter percent={metrics.memory.usedPercent} />
              </CardContent>
            </Card>
            {metrics.disks.map((disk) => (
              <Card key={disk.filesystem}>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <HardDriveIcon className="size-4" />
                    Disco {disk.mountpoint}
                  </CardTitle>
                  <CardDescription>
                    {disk.filesystem} · {formatBytes(disk.availableBytes)} liberi su{" "}
                    {formatBytes(disk.totalBytes)}
                  </CardDescription>
                </CardHeader>
                <CardContent className="flex flex-col gap-2">
                  <span className="text-xl font-semibold">
                    {formatPercent(100 - disk.usedPercent)}{" "}
                    <span className="text-sm font-normal text-muted-foreground">liberi</span>
                  </span>
                  <UsageMeter percent={100 - disk.usedPercent} criticalWhenLow />
                </CardContent>
              </Card>
            ))}
          </div>
        ) : (
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <ServerIcon className="size-4" />
                Metriche non disponibili
              </CardTitle>
              <CardDescription>
                Impossibile leggere le metriche di sistema dal server API.
              </CardDescription>
            </CardHeader>
          </Card>
        )}
      </section>
      <section className="flex flex-col gap-4">
        <h2 className="font-heading text-sm font-medium">Servizi</h2>
        <div className="grid auto-rows-min gap-4 md:grid-cols-3">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <ActivityIcon className="size-4" />
                Server API
                <Badge variant={serverOnline ? "secondary" : "destructive"} className="ml-auto">
                  {serverOnline ? "online" : "offline"}
                </Badge>
              </CardTitle>
              <CardDescription>API e interfaccia, senza privilegi</CardDescription>
            </CardHeader>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <DatabaseIcon className="size-4" />
                Database
                <Badge variant="secondary" className="ml-auto">
                  SQLite
                </Badge>
              </CardTitle>
              <CardDescription>Utenti e sessioni</CardDescription>
            </CardHeader>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <HardDriveIcon className="size-4" />
                System agent
                <Badge variant="outline" className="ml-auto">
                  socket locale
                </Badge>
              </CardTitle>
              <CardDescription>Operazioni privilegiate via @nyra/protocol</CardDescription>
            </CardHeader>
          </Card>
        </div>
      </section>
      {processSort && (
        <ProcessesDialog
          initialSort={processSort}
          summary={
            metrics &&
            `CPU ${formatPercent(metrics.cpu.usagePercent)} · RAM ${formatPercent(metrics.memory.usedPercent)}`
          }
          onClose={() => setProcessSort(null)}
        />
      )}
    </div>
  );
}
