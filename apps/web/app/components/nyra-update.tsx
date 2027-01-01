import { useCallback, useEffect, useState } from "react";
import { CircleCheckIcon, DownloadIcon, RefreshCwIcon, ScrollTextIcon } from "lucide-react";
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
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { apiFetch } from "~/lib/api";
import { post } from "~/lib/sites";

// Tipo speculare a @nyra/protocol (updates.ts).
type NyraStatus = {
  version: string;
  supported: boolean;
  next: string | null;
  checkedAt: string | null;
  error: string | null;
  job: { id: string; version: string; state: "running" | "success" | "error" } | null;
};

const RELEASES = "https://github.com/Michediana/Nyra/releases";

/** La versione di Nyra e il suo aggiornamento dalle release su GitHub. */
export function NyraUpdate({ isAdmin }: { isAdmin: boolean }) {
  const [status, setStatus] = useState<NyraStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const [shown, setShown] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      const response = await apiFetch("/api/nyra/update");
      if (response.ok) setStatus((await response.json()) as NyraStatus);
    } catch {
      // durante l'aggiornamento il pannello si ferma per qualche secondo
    }
  }, []);
  useEffect(() => void refresh(), [refresh]);

  const running = status?.job?.state === "running";
  useEffect(() => {
    if (!running) return;
    const interval = setInterval(() => void refresh(), 3_000);
    return () => clearInterval(interval);
  }, [refresh, running]);

  const start = async (action: "check" | "install") => {
    setBusy(true);
    setFailure(null);
    const result = await post(`/api/nyra/update/${action}`, {});
    setBusy(false);
    setFailure(result.error);
    if (action === "install" && result.jobId) setShown(result.jobId);
    void refresh();
  };

  if (!status) return null;
  const { version, supported, next, checkedAt, error, job } = status;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {running ? (
            <RefreshCwIcon className="size-4 shrink-0 animate-spin" />
          ) : supported && checkedAt && !next && !error ? (
            <CircleCheckIcon className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
          ) : null}
          {running
            ? `Aggiornamento a Nyra ${job?.version} in corso`
            : next
              ? `Nyra ${next} è disponibile`
              : supported
                ? `Nyra ${version}`
                : "Nyra, versione di sviluppo"}
        </CardTitle>
        <CardDescription>
          {!supported
            ? "Non viene da una release: si aggiorna da dove è stata compilata."
            : next
              ? `Ora è installata la ${version}.`
              : checkedAt
                ? `Ultimo controllo: ${new Date(checkedAt).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" })}.`
                : "Non risulta ancora nessun controllo."}{" "}
          {supported ? (
            <a className="underline" href={RELEASES} target="_blank" rel="noreferrer">
              Novità
            </a>
          ) : null}
        </CardDescription>
        {supported && isAdmin ? (
          <CardAction className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" disabled={busy || running} onClick={() => void start("check")}>
              <RefreshCwIcon data-icon="inline-start" />
              Controlla ora
            </Button>
            {next ? (
              <Button disabled={busy || running} onClick={() => setAsking(true)}>
                <DownloadIcon data-icon="inline-start" />
                Aggiorna Nyra
              </Button>
            ) : null}
          </CardAction>
        ) : null}
      </CardHeader>
      {failure || error || job ? (
        <CardContent className="flex flex-col gap-3">
          {failure || error ? (
            <p role="alert" className="text-sm text-destructive">
              {failure ?? `Controllo non riuscito: ${error}`}
            </p>
          ) : null}
          {job ? (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
              <span>
                Aggiornamento alla {job.version}:{" "}
                {job.state === "running" ? "in corso" : job.state === "success" ? "completato" : "non riuscito"}
              </span>
              <Button variant="ghost" size="sm" onClick={() => setShown(job.id)}>
                <ScrollTextIcon data-icon="inline-start" />
                Mostra il log
              </Button>
            </div>
          ) : null}
        </CardContent>
      ) : null}

      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Aggiornare Nyra alla {next}?</AlertDialogTitle>
            <AlertDialogDescription>
              Il pannello si ferma per qualche secondo, i siti restano online. Se la versione nuova non
              parte, torna da sola quella di adesso.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction onClick={() => void start("install")}>Aggiorna</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <JobLogDialog
        open={shown !== null}
        onOpenChange={(open) => !open && setShown(null)}
        jobId={shown}
        title="Aggiornamento di Nyra"
        pollPath="/api/nyra/update/job"
        onSettled={(done) => {
          // la webapp aperta è ancora quella vecchia
          if (running && done.state === "success") setTimeout(() => location.reload(), 1_500);
          else void refresh();
        }}
      />
    </Card>
  );
}
