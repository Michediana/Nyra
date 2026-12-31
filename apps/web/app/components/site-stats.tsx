import { useEffect, useState } from "react";
import { Link } from "react-router";
import { TriangleAlertIcon } from "lucide-react";
import { RangePicker } from "~/components/range-picker";
import { TimeChart } from "~/components/time-chart";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "~/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { UsageMeter } from "~/components/usage-meter";
import { formatBytes, formatPercent } from "~/lib/format";
import { readJson } from "~/lib/read";
import type { Site } from "~/lib/sites";
import { cn } from "~/lib/utils";

type Server = {
  cores: number;
  totalMemoryBytes: number;
  resources: boolean;
  phpLimit: number | null;
  memoryLimitBytes: number | null;
};
type Top = Array<{ name: string; requests: number; averageMs: number | null }>;

/** SiteStatsLiveResult in @nyra/protocol. */
type Live = Server & {
  step: number;
  traffic: Array<{ at: number; requests: number; errors: number; bytes: number }>;
  usage: Array<{ at: number; cpuPercent: number; memoryBytes: number; php: number }>;
  requests: number;
  averageMs: number | null;
  statuses: Array<{ status: number; requests: number }>;
  pages: Top;
  visitors: Top;
};

/** SiteStatsHistoryResult in @nyra/protocol. */
type History = Server & {
  step: number;
  points: Array<{
    at: number;
    requests: number;
    bytes: number;
    clientErrors: number;
    serverErrors: number;
    averageMs: number | null;
    cpuPercent: number;
    memoryBytes: number;
    phpPeak: number;
    limitedSeconds: number;
  }>;
};

const RANGES = [
  { value: "live", label: "Tempo reale", seconds: 300 },
  { value: "24h", label: "24 ore", seconds: 86_400 },
  { value: "7d", label: "7 giorni", seconds: 7 * 86_400 },
  { value: "30d", label: "30 giorni", seconds: 30 * 86_400 },
] as const;
type Range = (typeof RANGES)[number]["value"];

const LIVE_MS = 2000;
const HISTORY_MS = 60_000;

const formatCount = (value: number) => value.toLocaleString("it-IT", { maximumFractionDigits: 1 });
const formatMs = (value: number) =>
  value >= 1000
    ? `${(value / 1000).toLocaleString("it-IT", { maximumFractionDigits: 1 })} s`
    : `${Math.round(value)} ms`;
const formatRate = (value: number) =>
  `${value.toLocaleString("it-IT", { maximumFractionDigits: value < 10 ? 1 : 0 })}/s`;
const formatSpeed = (value: number) => `${formatBytes(value)}/s`;

const STATUS_NAMES: Record<number, string> = {
  200: "riuscite",
  206: "riuscite in parte",
  301: "reindirizzate",
  302: "reindirizzate",
  304: "già nella cache del browser",
  400: "richieste non valide",
  401: "serve l'accesso",
  403: "vietate",
  404: "pagine non trovate",
  429: "fermate dal limite di richieste",
  499: "abbandonate dal visitatore",
  500: "errori del sito",
  502: "il sito non ha risposto",
  503: "sito non disponibile",
  504: "risposta troppo lenta",
};

/** Ripete la lettura finché la scheda è aperta e visibile. */
function usePolled<T>(path: string, every: number) {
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

function Tile({ label, value, hint, percent }: { label: string; value: string; hint?: string; percent?: number }) {
  return (
    <Card className="gap-2">
      <CardHeader>
        <CardDescription>{label}</CardDescription>
        <CardTitle className="text-xl">{value}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        {percent === undefined ? null : <UsageMeter percent={percent} label={label} />}
        {hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
      </CardContent>
    </Card>
  );
}

function Warning({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3 rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400">
      <TriangleAlertIcon className="mt-0.5 size-4 shrink-0" />
      <div className="flex flex-col gap-1">
        <p className="font-medium">{title}</p>
        <p>{children}</p>
      </div>
    </div>
  );
}

function PhpLimitText({ site }: { site: Site }) {
  return (
    <>
      Le richieste in più aspettano e il sito rallenta. Cerca nell&apos;elenco qui sotto un indirizzo che
      ne fa troppe, da limitare nella{" "}
      <Link className="underline" to={`/webserver/${encodeURIComponent(site.domain)}?tab=waf`}>scheda WAF</Link>;
      se sono visite vere, alza i processi nella{" "}
      <Link className="underline" to={`/webserver/${encodeURIComponent(site.domain)}?tab=php`}>scheda PHP</Link>.
    </>
  );
}

function TopTable({ title, column, items }: { title: string; column: string; items: Top }) {
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>Ultimi 5 minuti</CardDescription>
      </CardHeader>
      <CardContent>
        {items.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nessuna richiesta.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{column}</TableHead>
                <TableHead className="text-right">Richieste</TableHead>
                <TableHead className="text-right">Tempo medio</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <TableRow key={item.name}>
                  <TableCell className="font-mono text-xs break-all whitespace-normal">{item.name}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatCount(item.requests)}</TableCell>
                  <TableCell className="text-right tabular-nums">
                    {item.averageMs === null ? "—" : formatMs(item.averageMs)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function LiveStats({ site }: { site: Site }) {
  const { state, error } = usePolled<Live>(
    `/api/sites/stats/live?domain=${encodeURIComponent(site.domain)}`,
    LIVE_MS,
  );
  if (!state) {
    return error ? (
      <p role="alert" className="text-sm text-destructive">{error}</p>
    ) : (
      <p className="text-sm text-muted-foreground">Leggo il traffico…</p>
    );
  }
  const { data } = state;
  const { traffic, usage, step } = data;
  const recent = traffic.slice(-5);
  const rate = recent.reduce((sum, point) => sum + point.requests, 0) / (recent.length * step);
  const failed = data.statuses.filter((item) => item.status >= 500).reduce((sum, item) => sum + item.requests, 0);
  const limited = data.statuses.find((item) => item.status === 429)?.requests ?? 0;
  const now = usage.at(-1);
  // un istante al limite è normale: conta se ci resta
  const { phpLimit } = data;
  const full = phpLimit !== null && usage.slice(-5).filter((point) => point.php >= phpLimit).length >= 3;
  const memoryLimit = data.memoryLimitBytes ?? data.totalMemoryBytes;
  // l'orario del server, non quello del browser
  const end = (traffic.at(-1)?.at ?? 0) + step;
  const window = { start: end - 300, end, step };
  const times = traffic.map((point) => point.at);
  const usageTimes = usage.map((point) => point.at);

  return (
    <>
      {error ? (
        <p role="alert" className="text-sm text-destructive">Dati fermi: {error}</p>
      ) : null}
      {full ? (
        <Warning title={`Il sito sta usando tutti i suoi ${data.phpLimit} processi PHP`}>
          <PhpLimitText site={site} />
        </Warning>
      ) : null}
      {limited > 0 ? (
        <Warning title={`${formatCount(limited)} richieste fermate dal limite del WAF negli ultimi 5 minuti`}>
          Qualcuno ne ha fatte più di quante ne permette la scheda WAF. Se è un visitatore vero, alza il
          limite.
        </Warning>
      ) : null}
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <Tile
          label="Richieste adesso"
          value={formatRate(rate)}
          hint={`${formatCount(data.requests)} negli ultimi 5 minuti`}
        />
        <Tile
          label="Tempo medio di risposta"
          value={data.averageMs === null ? "—" : formatMs(data.averageMs)}
          hint="Ultimi 5 minuti"
        />
        <Tile
          label="Errori del sito (5xx)"
          value={formatCount(failed)}
          hint={data.requests > 0 ? `${formatPercent((failed / data.requests) * 100)} delle richieste` : undefined}
        />
        {data.resources ? (
          <>
            <Tile
              label="CPU"
              value={now ? formatPercent(now.cpuPercent) : "…"}
              percent={now?.cpuPercent ?? 0}
              hint={`Di tutto il server (${data.cores} core)`}
            />
            <Tile
              label="RAM"
              value={now ? formatBytes(now.memoryBytes) : "…"}
              percent={now && memoryLimit > 0 ? (now.memoryBytes / memoryLimit) * 100 : 0}
              hint={`Su ${formatBytes(memoryLimit)} ${data.memoryLimitBytes === null ? "del server" : "ammessi per l'app"}`}
            />
            {data.phpLimit !== null ? (
              <Tile
                label="Processi PHP"
                value={now ? `${now.php} di ${data.phpLimit}` : "…"}
                percent={now ? (now.php / data.phpLimit) * 100 : 0}
                hint="Al lavoro adesso: uno per ogni pagina in esecuzione"
              />
            ) : null}
          </>
        ) : null}
      </div>
      <TimeChart
        {...window}
        title="Richieste al secondo"
        description="Tutte, comprese immagini e altri file"
        times={times}
        format={formatRate}
        series={[
          { name: "Tutte", values: traffic.map((point) => point.requests / step) },
          { name: "Errori 5xx", values: traffic.map((point) => point.errors / step) },
        ]}
      />
      <div className="grid gap-4 lg:grid-cols-2">
        {data.resources ? (
          <>
            <TimeChart
              {...window}
              title="CPU"
              description="Percentuale di tutto il server"
              times={usageTimes}
              atLeast={1}
              format={formatPercent}
              series={[{ name: "CPU", values: usage.map((point) => point.cpuPercent) }]}
            />
            <TimeChart
              {...window}
              title="RAM"
              times={usageTimes}
              binary
              atLeast={1024 * 1024}
              format={formatBytes}
              limit={data.memoryLimitBytes === null ? undefined : { name: "Limite", value: data.memoryLimitBytes }}
              series={[{ name: "RAM", values: usage.map((point) => point.memoryBytes) }]}
            />
            {data.phpLimit !== null ? (
              <TimeChart
                {...window}
                title="Processi PHP al lavoro"
                times={usageTimes}
                format={formatCount}
                limit={{ name: "Limite", value: data.phpLimit }}
                series={[{ name: "Processi", values: usage.map((point) => point.php) }]}
              />
            ) : null}
          </>
        ) : null}
        <TimeChart
          {...window}
          title="Dati inviati"
          times={times}
          binary
          format={formatSpeed}
          series={[{ name: "Inviati", values: traffic.map((point) => point.bytes / step) }]}
        />
      </div>
      <TopTable title="Chi chiede di più" column="Indirizzo IP" items={data.visitors} />
      <TopTable title="Le pagine più richieste" column="Pagina" items={data.pages} />
      <Card>
        <CardHeader>
          <CardTitle>Risposte</CardTitle>
          <CardDescription>Ultimi 5 minuti</CardDescription>
        </CardHeader>
        <CardContent>
          {data.statuses.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nessuna richiesta.</p>
          ) : (
            <ul className="flex flex-col gap-1 text-sm">
              {data.statuses.map((item) => (
                <li key={item.status} className="flex gap-3">
                  <span className="w-10 font-mono">{item.status}</span>
                  <span className="flex-1 text-muted-foreground">{STATUS_NAMES[item.status] ?? ""}</span>
                  <span className="tabular-nums">{formatCount(item.requests)}</span>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </>
  );
}

function HistoryStats({ site, range }: { site: Site; range: Exclude<Range, "live"> }) {
  const path = `/api/sites/stats/history?domain=${encodeURIComponent(site.domain)}&range=${range}`;
  const { state, error } = usePolled<History>(path, HISTORY_MS);
  if (!state) {
    return error ? (
      <p role="alert" className="text-sm text-destructive">{error}</p>
    ) : (
      <p className="text-sm text-muted-foreground">Leggo lo storico…</p>
    );
  }
  const { data } = state;
  const { points, step } = data;
  if (points.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        Ancora nessun dato: Nyra ne salva uno ogni cinque minuti.
      </p>
    );
  }
  const sum = (pick: (point: History["points"][number]) => number) =>
    points.reduce((total, point) => total + pick(point), 0);
  const requests = sum((point) => point.requests);
  const failed = sum((point) => point.serverErrors);
  const limitedMinutes = Math.round(sum((point) => point.limitedSeconds) / 60);
  const shownRange = RANGES.find((item) => state.path.endsWith(`=${item.value}`)) ?? RANGES[1];
  const chart = {
    times: points.map((point) => point.at),
    step,
    start: state.readAt - shownRange.seconds,
    end: state.readAt,
  };
  const every = step === 300 ? "ogni 5 minuti" : step === 3600 ? "ogni ora" : `ogni ${step / 3600} ore`;

  return (
    <div className={cn("flex flex-col gap-4", state.path !== path && "opacity-60")}>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      {limitedMinutes > 0 ? (
        <Warning
          title={`Per circa ${limitedMinutes === 1 ? "un minuto" : `${limitedMinutes} minuti`} il sito ha usato tutti i suoi processi PHP`}
        >
          In quei momenti le richieste in più hanno aspettato: nel grafico dei processi si vede quando.
        </Warning>
      ) : null}
      <div className="grid gap-4 sm:grid-cols-3">
        <Tile label="Richieste" value={formatCount(requests)} />
        <Tile label="Dati inviati" value={formatBytes(sum((point) => point.bytes))} />
        <Tile
          label="Errori del sito (5xx)"
          value={formatCount(failed)}
          hint={requests > 0 ? `${formatPercent((failed / requests) * 100)} delle richieste` : undefined}
        />
      </div>
      <TimeChart
        {...chart}
        title="Richieste"
        description={`Quante ${every}`}
        format={formatCount}
        series={[
          { name: "Tutte", values: points.map((point) => point.requests) },
          { name: "Errori 5xx", values: points.map((point) => point.serverErrors) },
          { name: "Errori 4xx", values: points.map((point) => point.clientErrors) },
        ]}
      />
      <div className="grid gap-4 lg:grid-cols-2">
        <TimeChart
          {...chart}
          title="Tempo medio di risposta"
          format={formatMs}
          series={[{ name: "Tempo medio", values: points.map((point) => point.averageMs) }]}
        />
        {data.resources ? (
          <>
            <TimeChart
              {...chart}
              title="CPU"
              description="Percentuale di tutto il server, in media"
              atLeast={1}
              format={formatPercent}
              series={[{ name: "CPU", values: points.map((point) => point.cpuPercent) }]}
            />
            <TimeChart
              {...chart}
              title="RAM"
              description="In media"
              binary
              atLeast={1024 * 1024}
              format={formatBytes}
              limit={data.memoryLimitBytes === null ? undefined : { name: "Limite", value: data.memoryLimitBytes }}
              series={[{ name: "RAM", values: points.map((point) => point.memoryBytes) }]}
            />
            {data.phpLimit !== null ? (
              <TimeChart
                {...chart}
                title="Processi PHP al lavoro"
                description="Il massimo visto"
                format={formatCount}
                limit={{ name: "Limite", value: data.phpLimit }}
                series={[{ name: "Processi", values: points.map((point) => point.phpPeak) }]}
              />
            ) : null}
          </>
        ) : null}
      </div>
    </div>
  );
}

export function SiteStats({ site }: { site: Site }) {
  const [range, setRange] = useState<Range>("live");
  return (
    <div className="flex flex-col gap-4">
      <RangePicker ranges={RANGES} value={range} onChange={setRange} />
      {site.enabled ? null : (
        <p className="text-sm text-muted-foreground">Il sito è spento: non riceve richieste.</p>
      )}
      {range === "live" ? <LiveStats site={site} /> : <HistoryStats site={site} range={range} />}
      <p className="text-xs text-muted-foreground">
        Il traffico viene dal log degli accessi, le risorse dai processi dell&apos;utente del sito: sono
        compresi cron e terminale, non il database. Lo storico resta 30 giorni.
      </p>
    </div>
  );
}
