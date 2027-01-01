import { useEffect, useState } from "react";
import { useRevalidator, useRouteLoaderData } from "react-router";
import {
  CircleCheckIcon,
  DownloadIcon,
  PowerIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
import { NyraUpdate } from "~/components/nyra-update";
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
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { apiFetch } from "~/lib/api";
import { post } from "~/lib/sites";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/updates";

// Tipi speculari a @nyra/protocol (updates.ts), come nelle altre pagine.
type Updates = {
  supported: boolean;
  message: string | null;
  error: string | null;
  packages: { name: string; current: string | null; next: string; security: boolean }[];
  held: number;
  checkedAt: string | null;
  rebootRequired: boolean;
  rebootPackages: string[];
  job: {
    id: string;
    kind: "check" | "install";
    state: "running" | "success" | "error";
    startedAt: string;
    finishedAt: string | null;
  } | null;
};

export async function clientLoader() {
  try {
    const response = await apiFetch("/api/system/updates");
    const body = (await response.json().catch(() => null)) as (Updates & { error?: string }) | null;
    if (!response.ok || !body) {
      return { updates: null, error: body?.error ?? `lettura non riuscita (HTTP ${response.status})` };
    }
    return { updates: body as Updates, error: null };
  } catch {
    return { updates: null, error: "server non raggiungibile" };
  }
}

const RUNNING_REFRESH_MS = 5_000;

const formatDate = (value: string) =>
  new Date(value).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

const TITLES = { check: "Ricerca di aggiornamenti", install: "Aggiornamento del sistema" };

/** Aspetta che il server si spenga e torni, poi ricarica la pagina. */
/** null se il server non risponde. */
const serverInstance = () =>
  fetch("/api/setup/status", { signal: AbortSignal.timeout(3_000) })
    .then(async (response) => (response.ok ? ((await response.json()) as { instance: string }).instance : null))
    .catch(() => null);

function Rebooting({ previous }: { previous: string | null }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const started = Date.now();
    let wentDown = false;
    let asking = false;
    const interval = setInterval(async () => {
      if (asking) return;
      asking = true;
      const current = await serverInstance();
      if (current === null || (previous !== null && current !== previous)) wentDown = true;
      if (current !== null && wentDown) {
        // l'agent può metterci qualche secondo in più del server: finché manca risponde 502
        const status = await fetch("/api/system/updates").then((response) => response.status, () => 0);
        if (status > 0 && status < 500) location.reload();
      }
      asking = false;
      if (Date.now() - started > 180_000) setSlow(true);
    }, 2_000);
    return () => clearInterval(interval);
  }, [previous]);
  return (
    <Card role="status">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <RefreshCwIcon className="size-4 shrink-0 animate-spin" />
          Il server si sta riavviando
        </CardTitle>
        <CardDescription>
          {slow
            ? "Ci sta mettendo più del solito: controlla la macchina dalla sua console o dal pannello del provider."
            : "La pagina si ricarica da sola appena torna raggiungibile."}
        </CardDescription>
      </CardHeader>
    </Card>
  );
}

type PageData = Route.ComponentProps["loaderData"];

export default function UpdatesPage({ loaderData }: Route.ComponentProps) {
  const isAdmin = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role === "admin";
  return (
    <div className="flex flex-col gap-4">
      <NyraUpdate isAdmin={isAdmin} />
      <SystemUpdates loaderData={loaderData} isAdmin={isAdmin} />
    </div>
  );
}

function SystemUpdates({ loaderData, isAdmin }: { loaderData: PageData; isAdmin: boolean }) {
  const { updates, error } = loaderData;
  const revalidator = useRevalidator();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [asking, setAsking] = useState<"install" | "reboot" | null>(null);
  const [shown, setShown] = useState<{ id: string; kind: "check" | "install" } | null>(null);
  const [rebooting, setRebooting] = useState<{ previous: string | null } | null>(null);

  const running = updates?.job?.state === "running";
  useEffect(() => {
    if (!running) return;
    const interval = setInterval(() => {
      if (!document.hidden && revalidator.state === "idle") void revalidator.revalidate();
    }, RUNNING_REFRESH_MS);
    return () => clearInterval(interval);
  }, [revalidator, running]);

  const start = async (kind: "check" | "install") => {
    setBusy(true);
    setFailure(null);
    const result = await post(`/api/system/updates/${kind}`, {});
    setBusy(false);
    setFailure(result.error);
    if (result.jobId) setShown({ id: result.jobId, kind });
    void revalidator.revalidate();
  };
  const reboot = async () => {
    setBusy(true);
    setFailure(null);
    const previous = await serverInstance();
    const result = await post("/api/system/reboot", {});
    setBusy(false);
    setFailure(result.error);
    if (result.error === null) setRebooting({ previous });
  };

  if (rebooting) return <Rebooting previous={rebooting.previous} />;
  if (!updates || !updates.supported) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Aggiornamenti di sistema</CardTitle>
          <CardDescription>{error ?? updates?.message}</CardDescription>
        </CardHeader>
      </Card>
    );
  }

  const { packages, held, checkedAt, rebootRequired, rebootPackages, job } = updates;
  const security = packages.filter((item) => item.security).length;
  const locked = !isAdmin || busy || running;
  const title = running
    ? `${TITLES[job?.kind ?? "install"]} in corso`
    : updates.error
      ? "Non riesco a leggere gli aggiornamenti"
      : packages.length === 0
        ? "Il sistema è aggiornato"
        : packages.length === 1
          ? "1 aggiornamento disponibile"
          : `${packages.length} aggiornamenti disponibili`;

  return (
    <div className="flex flex-col gap-4">
      {rebootRequired && !running ? (
        <Card className="bg-amber-500/10 ring-amber-500/50">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <TriangleAlertIcon className="size-4 shrink-0" />
              Serve un riavvio del server
            </CardTitle>
            <CardDescription className="text-foreground">
              Alcuni aggiornamenti sono installati ma non ancora in uso
              {rebootPackages.length > 0 ? `: ${rebootPackages.join(", ")}` : ""}.
            </CardDescription>
          </CardHeader>
          {isAdmin ? (
            <CardContent>
              <Button variant="outline" disabled={busy} onClick={() => setAsking("reboot")}>
                <PowerIcon data-icon="inline-start" />
                Riavvia il server
              </Button>
            </CardContent>
          ) : null}
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {running ? (
              <RefreshCwIcon className="size-4 shrink-0 animate-spin" />
            ) : packages.length === 0 && !updates.error ? (
              <CircleCheckIcon className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
            ) : null}
            {title}
          </CardTitle>
          <CardDescription>
            {security > 0 ? `${security} di sicurezza. ` : ""}
            {checkedAt ? `Ultimo controllo: ${formatDate(checkedAt)}.` : "Non risulta ancora nessun controllo."}
          </CardDescription>
          {isAdmin ? (
            <CardAction className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" disabled={locked} onClick={() => void start("check")}>
                <RefreshCwIcon data-icon="inline-start" />
                Controlla ora
              </Button>
              {packages.length > 0 || updates.error ? (
                <Button disabled={locked} onClick={() => setAsking("install")}>
                  <DownloadIcon data-icon="inline-start" />
                  Aggiorna
                </Button>
              ) : null}
            </CardAction>
          ) : null}
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {failure ? (
            <p role="alert" className="text-sm text-destructive">
              {failure}
            </p>
          ) : null}
          {updates.error && !running ? (
            <p className="text-sm whitespace-pre-wrap text-destructive">{updates.error}</p>
          ) : null}
          {job ? (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
              <span>
                {TITLES[job.kind]}
                {job.state === "running"
                  ? `: iniziato il ${formatDate(job.startedAt)}`
                  : `: ${job.state === "success" ? "completato" : "non riuscito"}, ${formatDate(job.finishedAt ?? job.startedAt)}`}
              </span>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setShown({ id: job.id, kind: job.kind })}
              >
                <ScrollTextIcon data-icon="inline-start" />
                Mostra il log
              </Button>
            </div>
          ) : null}
          {packages.length > 0 ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Pacchetto</TableHead>
                  <TableHead>Installata</TableHead>
                  <TableHead>Nuova</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {packages.map((item) => (
                  <TableRow key={item.name}>
                    <TableCell className="font-medium">
                      {item.name}
                      {item.security ? (
                        <Badge variant="destructive" className="ml-2">
                          sicurezza
                        </Badge>
                      ) : null}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {item.current ?? "nuovo pacchetto"}
                    </TableCell>
                    <TableCell>{item.next}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : null}
          {held > 0 ? (
            <p className="text-xs text-muted-foreground">
              {held === 1 ? "Un altro pacchetto è rimandato" : `Altri ${held} pacchetti sono rimandati`}{" "}
              dal sistema: di solito perché Ubuntu li distribuisce un po&apos; alla volta.
            </p>
          ) : null}
          <p className="text-xs text-muted-foreground">
            Sono i pacchetti di sistema. Nginx, PHP, database e le altre app di Nyra si aggiornano
            dall&apos;App Store.
          </p>
        </CardContent>
      </Card>

      <AlertDialog open={asking !== null} onOpenChange={(open) => !open && setAsking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {asking === "reboot" ? "Riavviare il server?" : "Aggiornare il sistema?"}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {asking === "reboot"
                ? "Siti, database e pannello saranno irraggiungibili finché il server non è ripartito."
                : "Alcuni servizi possono riavviarsi, con una breve interruzione dei siti. Puoi chiudere la pagina, ma non spegnere il server finché non ha finito. Le configurazioni modificate a mano restano come sono."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => void (asking === "reboot" ? reboot() : start("install"))}
            >
              {asking === "reboot" ? "Riavvia" : "Aggiorna"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <JobLogDialog
        open={shown !== null}
        onOpenChange={(open) => !open && setShown(null)}
        jobId={shown?.id ?? null}
        title={TITLES[shown?.kind ?? "install"]}
        pollPath="/api/system/updates/job"
        onSettled={() => void revalidator.revalidate()}
      />
    </div>
  );
}
