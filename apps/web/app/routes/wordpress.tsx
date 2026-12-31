import { useCallback, useEffect, useState } from "react";
import { Link, useRouteLoaderData } from "react-router";
import { DownloadIcon, LayersIcon, RefreshCwIcon } from "lucide-react";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Checkbox } from "~/components/ui/checkbox";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { readJson } from "~/lib/read";
import { post, sitePageUrl } from "~/lib/sites";
import { readWordPress, wordPressUpdates, type WordPressSummary } from "~/lib/wordpress";
import type { clientLoader as dashboardLoader } from "./dashboard";

const API = "/api/sites/wordpress";
const count = (site: WordPressSummary) => (site.core ? 1 : 0) + site.plugins + site.themes;

function describe(site: WordPressSummary) {
  return [
    site.core ? "WordPress" : "",
    site.plugins ? (site.plugins === 1 ? "1 plugin" : `${site.plugins} plugin`) : "",
    site.themes ? (site.themes === 1 ? "1 tema" : `${site.themes} temi`) : "",
  ]
    .filter(Boolean)
    .join(", ");
}

/** Aspetta la fine di un'operazione; restituisce l'errore. */
async function finished(jobId: string): Promise<string | null> {
  for (let failures = 0; failures < 10; ) {
    await new Promise((resolve) => setTimeout(resolve, 2000));
    const { data } = await readJson<{ state: string; error: string | null }>(
      `${API}/job/${encodeURIComponent(jobId)}`,
    );
    if (!data) failures++; // può essere un problema momentaneo di rete
    else if (data.state === "success") return null;
    else if (data.state === "error") return data.error ?? "errore sconosciuto";
    else failures = 0;
  }
  return "il server non risponde: l'operazione potrebbe essere ancora in corso";
}

async function update(domain: string): Promise<string | null> {
  const read = await readWordPress(domain);
  if (!read.data?.info) return read.error ?? read.data?.error ?? "WordPress non risponde";
  if (read.data.unlinked) return "il suo database non è collegato: aggiornalo dalla sua pagina";
  const found = wordPressUpdates(read.data.info);
  if (!found.core && found.plugins.length + found.themes.length === 0) return null;
  const started = await post(`${API}/update`, { domain, ...found, core: found.core ?? "none" });
  return started.error ?? (started.jobId ? finished(started.jobId) : null);
}

async function refresh(domain: string): Promise<string | null> {
  const result = await post(`${API}/refresh`, { domain, refresh: true });
  return result.error;
}

export default function WordPressSites() {
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const [sites, setSites] = useState<WordPressSummary[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const [working, setWorking] = useState<string | null>(null);
  const [failures, setFailures] = useState<Record<string, string>>({});

  const load = useCallback(async () => {
    const read = await readJson<{ sites: WordPressSummary[] }>(`${API}/list`);
    if (read.data) setSites(read.data.sites);
    setError(read.error);
  }, []);
  useEffect(() => {
    void load();
    const interval = setInterval(() => void load(), 10_000);
    return () => clearInterval(interval);
  }, [load]);

  // un sito per volta: il server deve restare veloce
  const each = async (domains: string[], run: (domain: string) => Promise<string | null>) => {
    setFailures({});
    for (const domain of domains) {
      setWorking(domain);
      const failure = await run(domain);
      if (failure) setFailures((all) => ({ ...all, [domain]: failure }));
      await load();
    }
    setWorking(null);
    setChosen([]);
  };

  if (!sites) {
    return (
      <p role={error ? "alert" : undefined} className={error ? "text-sm text-destructive" : "text-sm text-muted-foreground"}>
        {error ?? "Cerco i WordPress…"}
      </p>
    );
  }
  if (sites.length === 0) {
    return (
      <Empty className="flex-1 rounded-xl border border-dashed">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <LayersIcon />
          </EmptyMedia>
          <EmptyTitle>Nessun WordPress</EmptyTitle>
          <EmptyDescription>
            Crea un sito PHP da{" "}
            <Link to="/webserver" className="underline underline-offset-4">
              Siti web
            </Link>{" "}
            e installalo dalla sua scheda WordPress. Quelli già presenti compaiono qui da soli.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  const updatable = sites.filter((site) => count(site) > 0 && site.jobId === null);
  const selected = updatable.map((site) => site.domain).filter((domain) => chosen.includes(domain));
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          size="sm"
          disabled={!canOperate || working !== null || selected.length === 0}
          onClick={() => void each(selected, update)}
        >
          <DownloadIcon data-icon="inline-start" />
          Aggiorna i siti scelti
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={!canOperate || working !== null}
          onClick={() => void each(sites.filter((site) => site.jobId === null).map((site) => site.domain), refresh)}
        >
          <RefreshCwIcon data-icon="inline-start" className={working ? "animate-spin" : ""} />
          Cerca aggiornamenti
        </Button>
        <span role="status" className="text-sm text-muted-foreground">
          {working
            ? `${working}… Tieni aperta questa pagina.`
            : "Ogni sito viene prima salvato, poi controllato: se si rompe torna com'era."}
        </span>
      </div>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      <div className="overflow-x-auto rounded-xl border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-10">
                <Checkbox
                  aria-label="Scegli tutti i siti da aggiornare"
                  disabled={!canOperate || working !== null || updatable.length === 0}
                  checked={updatable.length > 0 && selected.length === updatable.length}
                  onCheckedChange={(value) => setChosen(value === true ? updatable.map((site) => site.domain) : [])}
                />
              </TableHead>
              <TableHead>Sito</TableHead>
              <TableHead>Versione</TableHead>
              <TableHead>Aggiornamenti</TableHead>
              <TableHead>Automatici</TableHead>
              <TableHead>Ultima ricerca</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {sites.map((site) => (
              <TableRow key={site.domain}>
                <TableCell>
                  <Checkbox
                    aria-label={`Scegli ${site.domain}`}
                    disabled={!canOperate || working !== null || !updatable.includes(site)}
                    checked={selected.includes(site.domain)}
                    onCheckedChange={(value) =>
                      setChosen(value === true ? [...chosen, site.domain] : chosen.filter((item) => item !== site.domain))
                    }
                  />
                </TableCell>
                <TableCell className="whitespace-normal">
                  <Link to={sitePageUrl(site.domain, "wordpress")} className="font-medium underline-offset-4 hover:underline">
                    {site.domain}
                  </Link>
                  {site.title ? <div className="text-xs text-muted-foreground">{site.title}</div> : null}
                  {[failures[site.domain], site.error, site.autoError].filter(Boolean).slice(0, 1).map((text) => (
                    <div key={text} role="alert" className="max-w-md text-xs break-words text-destructive">
                      {text}
                    </div>
                  ))}
                </TableCell>
                <TableCell>{site.version}</TableCell>
                <TableCell>
                  {site.jobId ? (
                    <Badge variant="outline">al lavoro</Badge>
                  ) : count(site) ? (
                    <Badge>{describe(site)}</Badge>
                  ) : site.checkedAt ? (
                    <Badge variant="secondary">aggiornato</Badge>
                  ) : (
                    <span className="text-muted-foreground">da cercare</span>
                  )}
                </TableCell>
                <TableCell>{site.managed ? "Nyra" : "WordPress"}</TableCell>
                <TableCell className="text-muted-foreground">
                  {site.checkedAt
                    ? new Date(site.checkedAt).toLocaleString("it-IT", { dateStyle: "short", timeStyle: "short" })
                    : "mai"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  );
}
