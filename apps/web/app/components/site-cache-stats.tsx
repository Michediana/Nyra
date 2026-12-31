import { useState } from "react";
import { RangePicker } from "~/components/range-picker";
import { TimeChart } from "~/components/time-chart";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "~/components/ui/card";
import { formatMs, formatPercent } from "~/lib/format";
import type { Site } from "~/lib/sites";
import { usePolled } from "~/lib/use-polled";

/** SiteCacheStatsResult in @nyra/protocol. */
type CacheStats = {
  step: number;
  points: Array<{ at: number; cached: number; site: number }>;
  hit: number;
  stale: number;
  miss: number;
  refused: number;
  visitor: number;
  uncovered: number;
  other: number;
  hitMs: number | null;
  siteMs: number | null;
};

const RANGES = [
  { value: "24h", label: "24 ore", seconds: 86_400 },
  { value: "7d", label: "7 giorni", seconds: 7 * 86_400 },
  { value: "30d", label: "30 giorni", seconds: 30 * 86_400 },
] as const;
type Range = (typeof RANGES)[number]["value"];

const count = (value: number) => value.toLocaleString("it-IT", { maximumFractionDigits: 1 });

const REASONS = [
  { key: "hit", label: "Dalla cache", hint: "Il sito non ha fatto niente." },
  { key: "miss", label: "Nuove o scadute", hint: "Le ha preparate il sito, e ora sono in cache." },
  {
    key: "refused",
    label: "Non salvabili",
    hint: "Le regole le ammettono, ma il sito imposta un cookie, vieta di salvarle o risponde con un errore o un redirect.",
  },
  { key: "visitor", label: "Visitatori con un cookie", hint: "Potrebbero aver fatto l'accesso." },
  { key: "uncovered", label: "Fuori dalle regole", hint: "Nessun percorso le comprende, o sono escluse." },
  { key: "other", label: "Altre richieste", hint: "Moduli inviati, richieste degli script e accessi con password." },
] as const;

/** Un consiglio, se c'è un motivo che pesa più degli altri. */
function advice(data: CacheStats, total: number): string | null {
  if (total < 20) return "Ci sono ancora poche visite: i numeri diventano utili con qualche decina di pagine.";
  const missed = total - data.hit;
  if (data.hit / total >= 0.8 || missed === 0) return null;
  const reasons = {
    miss: "Molte pagine scadono prima di essere richieste di nuovo: se il contenuto cambia di rado, allunga la durata.",
    refused:
      "Il sito non lascia salvare gran parte delle pagine ammesse, di solito perché imposta un cookie a ogni visitatore. Finché lo fa, la cache non può aiutarlo.",
    visitor:
      "Molti visitatori hanno un cookie che Nyra non conosce. Se non cambia ciò che vedono, aggiungilo ai cookie innocui.",
    uncovered: "Molte pagine non rientrano nelle regole: se sono uguali per tutti, aggiungi il loro percorso.",
  };
  const [key, value] = (Object.keys(reasons) as Array<keyof typeof reasons>)
    .map((item) => [item, data[item]] as const)
    .reduce((top, item) => (item[1] > top[1] ? item : top));
  return value / missed >= 0.5 ? reasons[key] : null;
}

function Figure({ label, value, hint }: { label: string; value: string; hint: string }) {
  return (
    <div className="flex flex-col gap-1">
      <p className="text-sm text-muted-foreground">{label}</p>
      <p className="text-xl font-semibold">{value}</p>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

/** Quanto lavora la cache di nginx di un sito. */
export function SiteCacheStats({ site }: { site: Site }) {
  const [range, setRange] = useState<Range>("24h");
  const { state, error } = usePolled<CacheStats>(
    `/api/sites/cache/stats?domain=${encodeURIComponent(site.domain)}&range=${range}`,
    15_000,
  );
  const data = state?.data;
  const total = data ? REASONS.reduce((sum, item) => sum + data[item.key], 0) : 0;
  const tip = data && total > 0 ? advice(data, total) : null;
  const shown = RANGES.find((item) => state?.path.endsWith(`=${item.value}`)) ?? RANGES[0];
  const faster =
    data?.hitMs != null && data.siteMs != null && data.siteMs > data.hitMs
      ? Math.round(data.siteMs / Math.max(data.hitMs, 1))
      : 0;

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>Come sta rispondendo</CardTitle>
          <CardDescription>
            Conta le pagine, senza immagini e altri file. Si aggiorna da sola.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <RangePicker ranges={RANGES} value={range} onChange={setRange} />
          {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
          {!data ? (
            error ? null : <p className="text-sm text-muted-foreground">Leggo le statistiche…</p>
          ) : total === 0 ? (
            <p className="text-sm text-muted-foreground">Nessuna pagina richiesta in questo periodo.</p>
          ) : (
            <>
              <div className="grid gap-4 sm:grid-cols-3">
                <Figure
                  label="Servite dalla cache"
                  value={formatPercent((data.hit / total) * 100)}
                  hint={`${count(data.hit)} pagine su ${count(total)}`}
                />
                <Figure
                  label="Tempo dalla cache"
                  value={data.hitMs === null ? "—" : data.hitMs < 1 ? "meno di 1 ms" : formatMs(data.hitMs)}
                  hint={faster > 1 ? `${(data.hitMs ?? 0) < 1 ? "Almeno" : "Circa"} ${count(faster)} volte più veloce del sito` : "In media"}
                />
                <Figure
                  label="Tempo dal sito"
                  value={data.siteMs === null ? "—" : formatMs(data.siteMs)}
                  hint="In media, per le pagine ammesse dalle regole"
                />
              </div>
              <ul className="flex flex-col gap-3">
                {REASONS.map((item) => {
                  const percent = (data[item.key] / total) * 100;
                  return (
                    <li key={item.key} className="flex flex-col gap-1">
                      <div className="flex items-baseline justify-between gap-3 text-sm">
                        <span className="font-medium">{item.label}</span>
                        <span className="text-muted-foreground tabular-nums">
                          {count(data[item.key])} · {formatPercent(percent)}
                        </span>
                      </div>
                      <div className="h-1.5 overflow-hidden rounded-full bg-muted-foreground/15">
                        <div
                          className="h-full rounded-full"
                          style={{
                            width: `${percent}%`,
                            background: item.key === "hit" ? "var(--series-1)" : "var(--series-2)",
                          }}
                        />
                      </div>
                      <p className="text-xs text-muted-foreground">
                        {item.hint}
                        {item.key === "hit" && data.stale > 0
                          ? ` ${count(data.stale)} erano copie scadute, servite mentre si aggiornavano o perché il sito era in errore.`
                          : ""}
                      </p>
                    </li>
                  );
                })}
              </ul>
              {tip ? <p className="rounded-lg border px-4 py-3 text-sm">{tip}</p> : null}
            </>
          )}
        </CardContent>
      </Card>
      {data && total > 0 ? (
        <TimeChart
          title="Pagine nel tempo"
          description={data.step === 300 ? "Quante ogni 5 minuti" : data.step === 3600 ? "Quante ogni ora" : "Quante ogni 4 ore"}
          times={data.points.map((point) => point.at)}
          step={data.step}
          start={(state?.readAt ?? 0) - shown.seconds}
          end={state?.readAt}
          format={count}
          series={[
            { name: "Dalla cache", values: data.points.map((point) => point.cached) },
            { name: "Dal sito", values: data.points.map((point) => point.site) },
          ]}
        />
      ) : null}
    </>
  );
}
