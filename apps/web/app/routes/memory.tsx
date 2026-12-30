import { useCallback, useEffect, useState } from "react";
import { Link, useRouteLoaderData } from "react-router";
import { CircleCheckIcon, SettingsIcon, TriangleAlertIcon } from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { ServiceDialog } from "~/components/service-dialog";
import { StackConfigDialog } from "~/components/stack-config-dialog";
import { Button } from "~/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "~/components/ui/card";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { UsageMeter, type MeterSeverity } from "~/components/usage-meter";
import { formatBytes } from "~/lib/format";
import {
  LEVEL_TITLE,
  readMemory,
  type MemoryEstimate,
  type MemoryItem,
  type MemorySuggestion,
} from "~/lib/memory";
import { useDashboardContext } from "~/lib/stack";
import type { clientLoader as dashboardLoader } from "./dashboard";

const REFRESH_MS = 10_000;

const limitsTab = (domain: string, app: string) =>
  `/webserver/${encodeURIComponent(domain)}?tab=${app === "node" ? "app" : "php"}`;

function explanation(estimate: MemoryEstimate): string {
  const swap =
    estimate.swapBytes > 0
      ? `Ci sono anche ${formatBytes(estimate.swapBytes)} di swap: evitano il blocco, ma quando si usano il server rallenta molto.`
      : "Non c'è swap: finita la RAM, il sistema chiude subito un servizio, di solito il database.";
  switch (estimate.level) {
    case "ok":
      return "Anche con tutte le richieste e le connessioni ammesse insieme resta spazio.";
    case "tight":
      return `Se tutti i siti arrivassero insieme ai loro limiti la RAM finirebbe. Succede di rado, per esempio con un picco di visite o di bot. ${swap}`;
    case "over":
      return `Basta che le cache si riempiano, e con il tempo succede. ${swap}`;
  }
}

function Summary({ estimate }: { estimate: MemoryEstimate }) {
  const usable = estimate.totalBytes - estimate.reserveBytes;
  const rows: { label: string; hint: string; bytes: number; severity: MeterSeverity }[] = [
    {
      label: "Adesso",
      hint: "RAM occupata in questo momento",
      bytes: estimate.nowBytes,
      severity: estimate.nowBytes > usable ? "danger" : "ok",
    },
    {
      label: "Uso normale",
      hint: "con le cache piene e poco traffico",
      bytes: estimate.steadyBytes,
      severity: estimate.steadyBytes > usable ? "danger" : "ok",
    },
    {
      label: "Caso peggiore",
      hint: "con tutte le richieste e le connessioni ammesse insieme",
      bytes: estimate.peakBytes,
      severity: estimate.peakBytes > usable ? (estimate.level === "over" ? "danger" : "warning") : "ok",
    },
  ];
  const Icon = estimate.level === "ok" ? CircleCheckIcon : TriangleAlertIcon;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Icon
            className={
              estimate.level === "ok"
                ? "size-4 shrink-0 text-emerald-600"
                : estimate.level === "tight"
                  ? "size-4 shrink-0 text-amber-600"
                  : "size-4 shrink-0 text-destructive"
            }
          />
          {LEVEL_TITLE[estimate.level]}
        </CardTitle>
        <CardDescription>{explanation(estimate)}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {rows.map((row) => (
          <div key={row.label} className="flex flex-col gap-1.5">
            <div className="flex flex-wrap items-baseline justify-between gap-x-4">
              <span className="text-sm">
                <span className="font-medium">{row.label}</span>{" "}
                <span className="text-xs text-muted-foreground">{row.hint}</span>
              </span>
              <span className="text-sm tabular-nums">
                {formatBytes(row.bytes)}{" "}
                <span className="text-muted-foreground">su {formatBytes(estimate.totalBytes)}</span>
              </span>
            </div>
            <UsageMeter
              label={row.label}
              percent={(row.bytes / estimate.totalBytes) * 100}
              severity={row.severity}
            />
          </div>
        ))}
        <p className="text-xs text-muted-foreground">
          È una stima. Comprende {formatBytes(estimate.otherBytes)} usati dal sistema, da Docker e
          dagli altri programmi; {formatBytes(estimate.reserveBytes)} vanno lasciati liberi.
        </p>
      </CardContent>
    </Card>
  );
}

const shown = (suggestion: MemorySuggestion, value: string) =>
  value === "0" ? "senza limite" : `${Number(value).toLocaleString("it-IT")} ${suggestion.unit}`;

export default function Memory() {
  const { stack, reloadStack } = useDashboardContext();
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const isAdmin = role === "admin";
  const canOperate = isAdmin || role === "operator";
  const [estimate, setEstimate] = useState<MemoryEstimate | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [opened, setOpened] = useState<{
    app: string;
    series: string;
    initial?: Record<string, string>;
  } | null>(null);

  const reload = useCallback(async () => {
    const result = await readMemory();
    if (result.estimate) setEstimate(result.estimate);
    setError(result.error);
  }, []);
  useEffect(() => {
    void reload();
    const interval = setInterval(() => {
      if (!document.hidden) void reload();
    }, REFRESH_MS);
    return () => clearInterval(interval);
  }, [reload]);

  const instance = stack?.instances.find(
    (item) => item.app === opened?.app && item.series === opened.series,
  );
  const app = stack?.apps.find((item) => item.id === opened?.app);

  const action = (item: MemoryItem) => {
    if (item.domain) {
      return (
        <Button variant="ghost" size="sm" asChild>
          <Link to={limitsTab(item.domain, item.app)}>
            <SettingsIcon data-icon="inline-start" />
            Limiti
          </Link>
        </Button>
      );
    }
    return (
      <Button
        variant="ghost"
        size="sm"
        aria-label={`Impostazioni di ${item.name}`}
        onClick={() => setOpened({ app: item.app, series: item.series })}
      >
        <SettingsIcon data-icon="inline-start" />
        Impostazioni
      </Button>
    );
  };

  return (
    <div className="flex flex-1 flex-col gap-6">
      {error ? (
        <p role="alert" className="flex items-center gap-2 text-sm text-destructive">
          <TriangleAlertIcon className="size-4 shrink-0" />
          Stima non disponibile: {error}.{estimate ? " Questa è l'ultima letta." : ""}
        </p>
      ) : null}
      {estimate ? (
        <>
          <Summary estimate={estimate} />
          {estimate.suggestions.length > 0 ? (
            <Card>
              <CardHeader>
                <CardTitle>Modifiche consigliate</CardTitle>
                <CardDescription>
                  Niente cambia da solo: scegline una, controlla il valore e salva.
                </CardDescription>
              </CardHeader>
              <CardContent>
                <ul className="flex flex-col divide-y">
                  {estimate.suggestions.map((suggestion) => (
                    <li
                      key={`${suggestion.id}-${suggestion.key}`}
                      className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0"
                    >
                      <div className="flex min-w-0 flex-1 basis-72 flex-col gap-0.5">
                        <p className="text-sm">
                          <span className="font-medium">{suggestion.name}</span> · {suggestion.label}:{" "}
                          {shown(suggestion, suggestion.current)} →{" "}
                          <span className="font-medium">{shown(suggestion, suggestion.value)}</span>
                        </p>
                        <p className="text-xs text-muted-foreground">{suggestion.reason}</p>
                      </div>
                      {suggestion.domain ? (
                        <Button variant="outline" size="sm" asChild>
                          <Link to={limitsTab(suggestion.domain, suggestion.app)}>Apri i limiti del sito</Link>
                        </Button>
                      ) : (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!isAdmin}
                          onClick={() =>
                            setOpened({
                              app: suggestion.app,
                              series: suggestion.series,
                              initial: { [suggestion.key]: suggestion.value },
                            })
                          }
                        >
                          Controlla e applica
                        </Button>
                      )}
                    </li>
                  ))}
                </ul>
              </CardContent>
            </Card>
          ) : null}
          <Card>
            <CardHeader>
              <CardTitle>Servizi e siti</CardTitle>
              <CardDescription>
                Quanta RAM usa ognuno e quanta può arrivare a usarne con le sue impostazioni.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {estimate.items.length === 0 ? (
                <p className="text-sm text-muted-foreground">Nessun servizio installato.</p>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Nome</TableHead>
                      <TableHead className="text-right">Adesso</TableHead>
                      <TableHead className="text-right">Uso normale</TableHead>
                      <TableHead className="text-right">Caso peggiore</TableHead>
                      <TableHead className="w-0">
                        <span className="sr-only">Azioni</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {estimate.items.map((item) => (
                      <TableRow
                        key={`${item.id}-${item.app}`}
                        className={item.running ? undefined : "text-muted-foreground"}
                      >
                        <TableCell className="min-w-64 whitespace-normal">
                          <div className="flex items-start gap-3">
                            <AppIcon app={item.app} />
                            <div className="flex min-w-0 flex-col gap-0.5">
                              <span className="font-medium">
                                {item.name}
                                {item.running ? "" : " (fermo, non conta)"}
                              </span>
                              <span className="text-xs text-muted-foreground">
                                {item.parts
                                  .map((part) => `${part.label}: ${formatBytes(part.peakBytes)}`)
                                  .join(" · ")}
                              </span>
                              {item.unlimited ? (
                                <span className="text-xs text-amber-700 dark:text-amber-400">
                                  {item.unlimited}
                                </span>
                              ) : null}
                            </div>
                          </div>
                        </TableCell>
                        <TableCell className="text-right tabular-nums">
                          {item.nowBytes === null ? "—" : formatBytes(item.nowBytes)}
                        </TableCell>
                        <TableCell className="text-right tabular-nums">
                          {formatBytes(item.steadyBytes)}
                        </TableCell>
                        <TableCell className="text-right tabular-nums">
                          {item.unlimited ? "almeno " : ""}
                          {formatBytes(item.peakBytes)}
                        </TableCell>
                        <TableCell className="text-right">{action(item)}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </>
      ) : error ? null : (
        <>
          <Skeleton className="h-64 rounded-xl" />
          <Skeleton className="h-64 rounded-xl" />
        </>
      )}
      {opened && app && instance ? (
        instance.serviceState !== null ? (
          <ServiceDialog
            app={app}
            instance={instance}
            isAdmin={isAdmin}
            canOperate={canOperate}
            initialTab="settings"
            initialSettings={opened.initial}
            onChanged={async () => {
              await Promise.all([reloadStack(), reload()]);
            }}
            onClose={() => setOpened(null)}
          />
        ) : (
          <StackConfigDialog
            app={app}
            instance={instance}
            initialSettings={opened.initial}
            onClose={() => {
              setOpened(null);
              void reload();
            }}
          />
        )
      ) : null}
    </div>
  );
}
