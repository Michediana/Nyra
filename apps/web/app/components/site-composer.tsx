import { useCallback, useEffect, useState } from "react";
import { DownloadIcon, RefreshCwIcon, ScrollTextIcon } from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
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
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import { Label } from "~/components/ui/label";
import { apiFetch } from "~/lib/api";
import { post, type Site } from "~/lib/sites";

type ComposerProject = {
  path: string;
  name: string;
  php: string;
  lock: boolean;
  vendor: boolean;
  packages: number;
};

/** SiteComposerResult in @nyra/protocol. */
type SiteComposerData = {
  problem: string | null;
  phpVersion: string | null;
  version: string | null;
  projects: ComposerProject[];
  jobId: string | null;
};

export function SiteComposer({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const [data, setData] = useState<SiteComposerData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [dev, setDev] = useState(false);
  const [updating, setUpdating] = useState<ComposerProject | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobOpen, setJobOpen] = useState(false);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/composer?domain=${encodeURIComponent(site.domain)}`);
      const body = (await response.json().catch(() => null)) as
        | (SiteComposerData & { error?: string })
        | null;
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
  // la versione di PHP si cambia da un'altra scheda
  useEffect(() => void load(), [load, site.phpVersion, site.engine]);

  // un lavoro lanciato prima, o da un altro admin: si rilegge finché non finisce
  const running = data?.jobId ?? null;
  useEffect(() => {
    if (!running) return;
    const interval = setInterval(() => void load(), 3000);
    return () => clearInterval(interval);
  }, [running, load]);

  const run = async (project: ComposerProject, action: "install" | "update") => {
    setBusy(true);
    const started = await post("/api/sites/composer", {
      domain: site.domain,
      path: project.path,
      action,
      dev,
    });
    setFailure(started.error);
    if (started.jobId) {
      setJobId(started.jobId);
      setJobOpen(true);
    }
    await load();
    setBusy(false);
  };

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p className="text-sm text-muted-foreground">Cerco i progetti Composer…</p>;

  const locked = !isAdmin || busy || running !== null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>Composer</CardTitle>
        <CardDescription>
          {data.problem ??
            `Installa le dipendenze del sito con PHP ${data.phpVersion}. ${
              data.version
                ? `Versione ${data.version}, tenuta da Nyra.`
                : "Nyra scarica Composer al primo uso."
            }`}
        </CardDescription>
      </CardHeader>
      {data.problem ? null : (
        <CardContent className="flex flex-col gap-4">
          {data.projects.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              Nessun composer.json nella cartella del sito. Carica il progetto, oppure creane uno dal
              terminale con <code>composer create-project</code> o <code>composer require</code>.
            </p>
          ) : (
            <>
              <ul className="flex flex-col divide-y rounded-lg border">
                {data.projects.map((project) => (
                  <li key={project.path} className="flex flex-wrap items-center gap-3 px-4 py-3">
                    <div className="flex min-w-0 flex-1 basis-60 flex-col gap-1">
                      <span className="font-mono text-sm break-all">
                        {project.path ? `${project.path}/composer.json` : "composer.json"}
                      </span>
                      <span className="text-xs break-words text-muted-foreground">
                        {[
                          project.name,
                          project.packages === 1 ? "1 dipendenza" : `${project.packages} dipendenze`,
                          project.php ? `richiede PHP ${project.php}` : "",
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </span>
                      <div className="flex flex-wrap gap-1.5">
                        <Badge variant={project.vendor ? "secondary" : "outline"}>
                          {project.vendor ? "dipendenze presenti" : "da installare"}
                        </Badge>
                        {project.lock ? null : <Badge variant="outline">senza composer.lock</Badge>}
                      </div>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" disabled={locked} onClick={() => void run(project, "install")}>
                        <DownloadIcon data-icon="inline-start" />
                        Installa
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={locked}
                        onClick={() => setUpdating(project)}
                      >
                        <RefreshCwIcon data-icon="inline-start" />
                        Aggiorna dipendenze
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
              <Label className="font-normal">
                <Checkbox
                  checked={dev}
                  disabled={locked}
                  onCheckedChange={(value) => setDev(value === true)}
                />
                Anche i pacchetti di sviluppo (su un sito pubblico di solito no)
              </Label>
              <p className="text-xs text-muted-foreground">
                Installa usa le versioni scritte in composer.lock, e se manca lo crea. Aggiorna
                dipendenze cerca le più recenti ammesse da composer.json e lo riscrive.
                {isAdmin
                  ? ""
                  : " Serve un amministratore: Composer può eseguire i comandi scritti nel progetto."}
              </p>
            </>
          )}
          {running && !jobOpen ? (
            <Button
              variant="outline"
              size="sm"
              className="self-start"
              onClick={() => {
                setJobId(running);
                setJobOpen(true);
              }}
            >
              <ScrollTextIcon data-icon="inline-start" />
              Composer è al lavoro: apri il log
            </Button>
          ) : null}
          {failure ? (
            <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
              {failure}
            </p>
          ) : null}
        </CardContent>
      )}
      <AlertDialog open={updating !== null} onOpenChange={(open) => (open ? null : setUpdating(null))}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Aggiornare le dipendenze di {site.domain}?</AlertDialogTitle>
            <AlertDialogDescription>
              Composer cambia le versioni dei pacchetti direttamente sul sito e riscrive composer.lock:
              qualcosa potrebbe smettere di funzionare. Se il sito si pubblica da Git, è meglio
              aggiornare nel progetto e poi fare un deploy, che sostituirebbe il composer.lock scritto
              qui.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (updating) void run(updating, "update");
                setUpdating(null);
              }}
            >
              Aggiorna
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={jobId}
        title={`Composer — ${site.domain}`}
        pollPath="/api/sites/composer/job"
        onSettled={() => void load()}
      />
    </Card>
  );
}
