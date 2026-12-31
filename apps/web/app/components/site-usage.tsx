import { Link } from "react-router";
import { Tooltip, TooltipContent, TooltipTrigger } from "~/components/ui/tooltip";
import { formatBytes, formatMs, formatPercent } from "~/lib/format";
import { sitePageUrl, type Site } from "~/lib/sites";
import { cn } from "~/lib/utils";

/** SiteStatsUsageResult in @nyra/protocol. */
export type SitesUsage = {
  cores: number;
  totalMemoryBytes: number;
  sites: Array<{
    domain: string;
    /** null se il sito non ha un utente suo. */
    cpuPercent: number | null;
    memoryBytes: number | null;
    /** Pagine degli ultimi cinque minuti, senza immagini e altri file. */
    pages: number;
    averageMs: number | null;
    memoryLimitBytes: number | null;
  }>;
};

/** Oltre, chi visita il sito se ne accorge. */
const SLOW_MS = 800;
const VERY_SLOW_MS = 2000;

const CUBES = [1, 2, 3, 4, 5];

/** Un cubetto ogni 20%; sotto l'1% sono tutti spenti. */
function Cubes({ label, percent }: { label: string; percent: number }) {
  const lit = percent < 1 ? 0 : Math.min(CUBES.length, Math.ceil(percent / 20));
  return (
    <span className="flex items-center gap-1.5">
      <span className="w-7 text-[11px] text-muted-foreground">{label}</span>
      <span className="flex gap-0.5">
        {CUBES.map((cube) => (
          <span
            key={cube}
            className={cn(
              "size-2.5 rounded-[3px]",
              cube > lit && "bg-muted-foreground/20",
              cube <= lit && (lit === 5 ? "bg-red-600" : lit === 4 ? "bg-amber-500" : "bg-primary"),
            )}
          />
        ))}
      </span>
    </span>
  );
}

/** CPU, RAM e tempo di risposta di un sito nell'elenco. Porta alle statistiche. */
export function SiteUsage({ site, usage }: { site: Site; usage: SitesUsage | undefined }) {
  const used = usage?.sites.find((item) => item.domain === site.domain);
  if (!usage || !used || !site.enabled) return <span className="text-muted-foreground">—</span>;
  const memoryTotal = used.memoryLimitBytes ?? usage.totalMemoryBytes;
  const { averageMs, pages } = used;
  // l'app dietro un proxy non gira con l'utente del sito: uno zero ingannerebbe
  const cpuPercent = site.kind === "proxy" ? null : used.cpuPercent;
  const memoryBytes = site.kind === "proxy" ? null : used.memoryBytes;
  const memoryPercent = memoryTotal > 0 ? ((memoryBytes ?? 0) / memoryTotal) * 100 : 0;
  const slowness =
    averageMs === null || averageMs < SLOW_MS ? "" : averageMs < VERY_SLOW_MS ? "lento" : "molto lento";
  const resources =
    cpuPercent === null || memoryBytes === null
      ? []
      : [
          `CPU ${formatPercent(cpuPercent)} del server (${usage.cores} core)`,
          `RAM ${formatBytes(memoryBytes)} su ${formatBytes(memoryTotal)} ${
            used.memoryLimitBytes === null ? "del server" : "ammessi per l'app"
          }`,
        ];
  const response =
    averageMs === null
      ? "Nessuna pagina richiesta negli ultimi 5 minuti"
      : `Risposta in ${formatMs(averageMs)}${slowness ? ` (${slowness})` : ""}, media di ${pages.toLocaleString("it-IT")} ${
          pages === 1 ? "pagina" : "pagine"
        } in 5 minuti`;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Link
          to={sitePageUrl(site.domain, "stats")}
          aria-label={`Utilizzo di ${site.domain}: ${[...resources, response].join(", ")}`}
          className="inline-flex flex-col gap-1 rounded-md border px-2 py-1 hover:bg-muted/50"
        >
          {cpuPercent === null ? null : (
            <>
              <Cubes label="CPU" percent={cpuPercent} />
              <Cubes label="RAM" percent={memoryPercent} />
            </>
          )}
          <span className="flex items-center gap-1.5 text-[11px]">
            <span className="w-7 text-muted-foreground">Risp.</span>
            <span
              className={cn(
                "font-medium tabular-nums",
                averageMs === null && "text-muted-foreground",
                slowness === "lento" && "text-amber-600 dark:text-amber-400",
                slowness === "molto lento" && "text-red-600 dark:text-red-400",
              )}
            >
              {averageMs === null ? "—" : formatMs(averageMs)}
            </span>
          </span>
        </Link>
      </TooltipTrigger>
      <TooltipContent>
        <div className="flex flex-col gap-0.5">
          {resources.map((text) => (
            <span key={text}>{text}</span>
          ))}
          <span>{response}</span>
          <span className="opacity-70">
            {resources.length > 0 ? "CPU e RAM dell'ultimo minuto, senza il database. " : ""}Nei tempi non
            contano immagini e altri file
          </span>
        </div>
      </TooltipContent>
    </Tooltip>
  );
}
