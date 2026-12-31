import { useCallback, useEffect, useState } from "react";
import { SiteCacheRules, type CacheRules } from "~/components/site-cache-rules";
import { SiteCacheStats } from "~/components/site-cache-stats";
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
  server: "openlitespeed" | "nginx";
  enabled: boolean;
  problem: string | null;
  bytes: number;
  prestashop: boolean;
  wordpress: boolean;
  rules: CacheRules;
  rulesProblem: string | null;
  browser: boolean;
  browserProblem: string | null;
};

export function SiteCache({ site, isAdmin, canOperate }: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const [data, setData] = useState<SiteCacheData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<(PostResult & { path: string; done: string }) | null>(null);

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
    setResult({ ...next, path, done });
    setBusy(false);
  };

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p className="text-sm text-muted-foreground">Leggo lo stato della cache…</p>;

  const active = data.enabled && data.problem === null && site.enabled;
  const nginx = data.server === "nginx";
  // nginx salva solo con le regole
  const saving = active && (!nginx || (data.rules.enabled && data.rules.paths.length > 0));
  const browserResult = result?.path === "/api/sites/cache/browser" ? result : null;
  const pagesResult = browserResult ? null : result;
  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle>Cache del browser</CardTitle>
          <CardDescription>
            Il browser di chi visita tiene immagini, caratteri, stili e script, e dalla seconda pagina non
            li riscarica.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Label className="font-normal">
            <Switch
              checked={data.browser}
              disabled={!isAdmin || busy || (!data.browser && data.browserProblem !== null)}
              onCheckedChange={(enabled) =>
                void run(
                  "/api/sites/cache/browser",
                  { enabled },
                  enabled ? "Cache del browser accesa." : "Cache del browser spenta.",
                )
              }
            />
            {data.browser ? "Accesa" : "Spenta"}
          </Label>
          {data.browserProblem ? (
            <p className="text-sm text-muted-foreground">{data.browserProblem}</p>
          ) : (
            <p className="text-xs text-muted-foreground">
              Un anno per i file con la versione nell&apos;indirizzo, come app.3f2a9c1b.js o style.css?v=2.
              Per gli altri un giorno, e un&apos;ora per stili e script: se sostituisci un file tenendo lo
              stesso nome, chi l&apos;ha già scaricato può vedere il vecchio fino ad allora. Se il sito indica
              già una durata, vale la sua.
            </p>
          )}
          {browserResult ? (
            <p
              role={browserResult.error ? "alert" : "status"}
              className={`text-sm whitespace-pre-wrap ${browserResult.error ? "text-destructive" : "text-muted-foreground"}`}
            >
              {browserResult.error ?? browserResult.warning ?? browserResult.done}
            </p>
          ) : null}
        </CardContent>
      </Card>
      {site.kind === "static" ? null : (
        <>
          <Card>
            <CardHeader>
              <CardTitle>{nginx ? "Cache delle pagine" : "Cache LiteSpeed"}</CardTitle>
              <CardDescription>
                {nginx
                  ? "nginx tiene una copia delle pagine e la serve senza disturbare il sito. Quali, lo decidi con le regole qui sotto: senza, accenderla non cambia niente. Se il sito va in errore, i visitatori ricevono l'ultima copia buona."
                  : "Le pagine già pronte vengono servite senza passare da PHP. Quali salvare lo decide il sito, con un plugin compatibile come LiteSpeed Cache per WordPress, oppure lo decidi tu con le regole qui sotto. Senza, accenderla non cambia niente."}
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              {data.prestashop && !nginx ? (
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
              {active && !saving ? (
                <p className="text-sm text-amber-700 dark:text-amber-400">
                  Accesa, ma non salva ancora niente: indica qui sotto quali pagine.
                </p>
              ) : active ? (
                <p className="text-sm text-muted-foreground">
                  Spazio occupato: {formatBytes(data.bytes)}
                  {nginx ? " su 256 MB al massimo" : ""}
                </p>
              ) : null}
            </CardContent>
            <CardFooter className="flex flex-wrap items-center gap-3">
              <Button
                type="button"
                variant="outline"
                disabled={!canOperate || busy || !saving}
                onClick={() => void run("/api/sites/cache/clear", {}, "Cache svuotata.")}
              >
                {busy ? "Attendi…" : "Svuota cache"}
              </Button>
              {pagesResult?.error ? (
                <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">{pagesResult.error}</p>
              ) : pagesResult ? (
                <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
                  {pagesResult.warning ?? pagesResult.done}
                </p>
              ) : nginx ? (
                <p className="text-xs text-muted-foreground">
                  Per controllare: l&apos;intestazione X-Nyra-Cache della pagina dice HIT se arriva dalla cache. Dopo un deploy da Git si svuota da sola.
                </p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  Svuotala anche dopo aver cambiato le impostazioni del plugin: OpenLiteSpeed rilegge così
                  i file .htaccess.
                </p>
              )}
            </CardFooter>
          </Card>
          {nginx && saving ? <SiteCacheStats site={site} /> : null}
          <SiteCacheRules
            site={site}
            nginx={nginx}
            rules={data.rules}
            problem={data.rulesProblem}
            cacheOn={active}
            wordpress={data.wordpress}
            isAdmin={isAdmin}
            onSaved={load}
          />
        </>
      )}
    </div>
  );
}
