import { useCallback, useEffect, useState } from "react";
import { SiteCacheRules, type CacheRules } from "~/components/site-cache-rules";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Label } from "~/components/ui/label";
import { Switch } from "~/components/ui/switch";
import { apiFetch } from "~/lib/api";
import { formatBytes } from "~/lib/format";
import { post, type PostResult, type Site } from "~/lib/sites";

/** SiteCacheResult in @nyra/protocol. */
type SiteCacheData = {
  enabled: boolean;
  problem: string | null;
  bytes: number;
  prestashop: boolean;
  wordpress: boolean;
  rules: CacheRules;
  rulesProblem: string | null;
};

export function SiteCache({ site, isAdmin, canOperate }: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const [data, setData] = useState<SiteCacheData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<(PostResult & { done: string }) | null>(null);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/cache?domain=${encodeURIComponent(site.domain)}`);
      const body = (await response.json().catch(() => null)) as (SiteCacheData & { error?: string }) | null;
      if (response.ok && body) {
        setData(body);
        setError(null);
      } else {
        setError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, [site.domain]);
  // il redirect a HTTPS decide se la cache si può usare
  useEffect(() => void load(), [load, site.ssl.redirectHttp, site.certificateReady]);

  const run = async (path: string, payload: object, done: string) => {
    setBusy(true);
    setResult(null);
    const next = await post(path, { domain: site.domain, ...payload });
    await load();
    setResult({ ...next, done });
    setBusy(false);
  };

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p className="text-sm text-muted-foreground">Leggo lo stato della cache…</p>;

  const active = data.enabled && data.problem === null && site.enabled;
  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle>Cache LiteSpeed</CardTitle>
          <CardDescription>
            Le pagine già pronte vengono servite senza passare da PHP. Quali salvare lo decide il sito,
            con un plugin compatibile come LiteSpeed Cache per WordPress, oppure lo decidi tu con le
            regole qui sotto. Senza, accenderla non cambia niente.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {data.prestashop ? (
            <p
              role="alert"
              className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400"
            >
              Con PrestaShop non accenderla: il modulo LiteSpeed Cache (provata la versione 1.6.2) ha
              bisogno di una funzione che OpenLiteSpeed non ha, e un cliente può vedere le pagine con
              il nome di un altro.
            </p>
          ) : null}
          <Label className="font-normal">
            <Switch
              checked={data.enabled}
              disabled={!isAdmin || busy || (!data.enabled && data.problem !== null)}
              onCheckedChange={(enabled) =>
                void run("/api/sites/cache", { enabled }, enabled ? "Cache accesa." : "Cache spenta e svuotata.")
              }
            />
            {data.enabled ? "Accesa" : "Spenta"}
          </Label>
          {data.problem ? (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              {data.enabled ? "Accesa, ma per ora non viene usata. " : ""}
              {data.problem}
            </p>
          ) : null}
          {active ? (
            <p className="text-sm text-muted-foreground">Spazio occupato: {formatBytes(data.bytes)}</p>
          ) : null}
        </CardContent>
        <CardFooter className="flex flex-wrap items-center gap-3">
          <Button
            type="button"
            variant="outline"
            disabled={!canOperate || busy || !active}
            onClick={() => void run("/api/sites/cache/clear", {}, "Cache svuotata.")}
          >
            {busy ? "Attendi…" : "Svuota cache"}
          </Button>
          {result?.error ? (
            <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">{result.error}</p>
          ) : result ? (
            <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
              {result.warning ?? result.done}
            </p>
          ) : (
            <p className="text-xs text-muted-foreground">
              Svuotala anche dopo aver cambiato le impostazioni del plugin: OpenLiteSpeed rilegge così
              i file .htaccess.
            </p>
          )}
        </CardFooter>
      </Card>
      <SiteCacheRules
        site={site}
        rules={data.rules}
        problem={data.rulesProblem}
        cacheOn={active}
        wordpress={data.wordpress}
        isAdmin={isAdmin}
        onSaved={load}
      />
    </div>
  );
}
