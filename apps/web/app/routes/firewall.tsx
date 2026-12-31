import { useEffect, useRef, useState } from "react";
import { useRevalidator, useRouteLoaderData } from "react-router";
import {
  DownloadIcon,
  LockIcon,
  PlusIcon,
  ShieldCheckIcon,
  ShieldOffIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { FirewallRuleDialog, type RuleDraft } from "~/components/firewall-rule-dialog";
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
import { Label } from "~/components/ui/label";
import { apiFetch } from "~/lib/api";
import { post } from "~/lib/sites";
import { Switch } from "~/components/ui/switch";
import { cn } from "~/lib/utils";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/firewall";

// Tipi speculari a @nyra/protocol (firewall.ts), come nelle altre pagine.
type Reach = "open" | "partial" | "closed" | "unknown";

type Rule = {
  id: string;
  text: string;
  custom: boolean;
  reserved: boolean;
  action: string;
  protocol: string;
  ports: string;
  source: string;
  comment: string;
};

type Listener = {
  port: number;
  protocol: string;
  process: string;
  docker: boolean;
  reserved: boolean;
  reach: Reach;
  reachActive: Reach;
};

type Firewall = {
  supported: boolean;
  message: string | null;
  installable: boolean;
  engine: "ufw" | "firewalld";
  active: boolean;
  defaultDeny: boolean;
  panelPorts: number[];
  rules: Rule[];
  listening: Listener[];
  automatic: { port: number; label: string }[];
  docker: { installed: boolean; ready: boolean; enabled: boolean };
  pending: { what: string; secondsLeft: number } | null;
};

const engineName = (firewall: Firewall | null) => (firewall?.engine === "firewalld" ? "firewalld" : "UFW");

export async function clientLoader() {
  try {
    const response = await apiFetch("/api/firewall");
    const body = (await response.json().catch(() => null)) as (Firewall & { error?: string }) | null;
    if (!response.ok || !body) {
      return { firewall: null, error: body?.error ?? `lettura non riuscita (HTTP ${response.status})` };
    }
    return { firewall: body as Firewall, error: null };
  } catch {
    return { firewall: null, error: "server non raggiungibile" };
  }
}

const REFRESH_MS = 10_000;
const PENDING_REFRESH_MS = 2_000;

const ACTIONS: Record<string, string> = {
  allow: "Consenti",
  limit: "Consenti con limite",
  deny: "Blocca",
  reject: "Rifiuta",
};

const REACH: Record<Reach, { label: string; className: string }> = {
  open: { label: "Aperta a tutti", className: "text-amber-700 dark:text-amber-400" },
  partial: { label: "Solo da alcuni indirizzi", className: "" },
  closed: { label: "Bloccata", className: "text-emerald-700 dark:text-emerald-400" },
  unknown: { label: "Dipende da una regola manuale", className: "text-muted-foreground" },
};

const protocolLabel = (protocol: string) =>
  protocol === "any" ? "TCP e UDP" : protocol.toUpperCase();

function PendingBanner({
  pending,
  canConfirm,
  busy,
  onConfirm,
  onCancel,
}: {
  pending: NonNullable<Firewall["pending"]>;
  canConfirm: boolean;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  // tra una lettura e l'altra i secondi li conta la pagina
  const [seconds, setSeconds] = useState(pending.secondsLeft);
  useEffect(() => {
    setSeconds(pending.secondsLeft);
    const interval = setInterval(() => setSeconds((value) => Math.max(0, value - 1)), 1_000);
    return () => clearInterval(interval);
  }, [pending]);
  return (
    <Card className="bg-amber-500/10 ring-amber-500/50" role="alert">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <TriangleAlertIcon className="size-4 shrink-0" />
          Funziona ancora tutto?
        </CardTitle>
        <CardDescription className="text-foreground">
          Modifica: {pending.what}. Apri una nuova connessione SSH e controlla i siti, poi conferma.
          Senza conferma torna tutto com&apos;era tra{" "}
          <strong className="tabular-nums">{seconds} secondi</strong>.
        </CardDescription>
      </CardHeader>
      {canConfirm ? (
        <CardContent className="flex flex-wrap gap-2">
          <Button disabled={busy} onClick={onConfirm}>
            Funziona, conferma
          </Button>
          <Button variant="outline" disabled={busy} onClick={onCancel}>
            Annulla subito
          </Button>
        </CardContent>
      ) : null}
    </Card>
  );
}

export default function FirewallPage({ loaderData }: Route.ComponentProps) {
  const { firewall, error } = loaderData;
  const isAdmin = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role === "admin";
  const revalidator = useRevalidator();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [draft, setDraft] = useState<RuleDraft | null>(null);
  const [asking, setAsking] = useState<"enable" | "disable" | "docker" | null>(null);
  const [removing, setRemoving] = useState<Rule | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);

  const pending = firewall?.pending ?? null;
  const waiting = pending !== null;
  useEffect(() => {
    const interval = setInterval(
      () => {
        if (!document.hidden && revalidator.state === "idle") void revalidator.revalidate();
      },
      waiting ? PENDING_REFRESH_MS : REFRESH_MS,
    );
    return () => clearInterval(interval);
  }, [revalidator, waiting]);

  // una modifica in attesa sparita senza una risposta da questa pagina è scaduta
  const answered = useRef(false);
  const wasWaiting = useRef(false);
  useEffect(() => {
    if (!firewall) return;
    if (waiting) {
      answered.current = false;
      setNotice(null);
    } else if (wasWaiting.current && !answered.current) {
      setNotice("L'attesa è finita. Se nessuno ha confermato, le regole sono tornate quelle di prima.");
    }
    wasWaiting.current = waiting;
  }, [firewall, waiting]);

  /** Restituisce l'errore, null se è andata bene. */
  const send = async (operation: string, payload: object = {}) => {
    setBusy(true);
    setFailure(null);
    setNotice(null);
    const result = await post(`/api/firewall/${operation}`, payload);
    if (result.error === null && (operation === "confirm" || operation === "cancel")) {
      answered.current = true;
    }
    if (result.jobId) setJobId(result.jobId);
    await revalidator.revalidate();
    setBusy(false);
    return result.error;
  };
  const run = async (operation: string, payload?: object) =>
    setFailure(await send(operation, payload));

  const refresh = () => void revalidator.revalidate();
  const install = (
    <JobLogDialog
      open={jobId !== null}
      onOpenChange={(open) => !open && setJobId(null)}
      jobId={jobId}
      title={`Installazione di ${engineName(firewall)}`}
      pollPath="/api/firewall/job"
      onSettled={refresh}
    />
  );
  const failureText = failure ? (
    <p role="alert" className="text-sm text-destructive">
      {failure}
    </p>
  ) : null;

  if (!firewall || !firewall.supported) {
    return (
      <>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldOffIcon className="size-4" />
              Firewall non disponibile
            </CardTitle>
            <CardDescription>{error ?? firewall?.message}</CardDescription>
          </CardHeader>
          {firewall?.installable ? (
            <CardContent className="flex flex-col items-start gap-2">
              {failureText}
              <Button disabled={!isAdmin || busy} onClick={() => void run("install")}>
                <DownloadIcon data-icon="inline-start" />
                Installa {engineName(firewall)}
              </Button>
              <p className="text-xs text-muted-foreground">
                L&apos;installazione non blocca niente: il firewall resta spento finché non lo accendi.
              </p>
            </CardContent>
          ) : null}
        </Card>
        {install}
      </>
    );
  }

  const { active, rules, listening, automatic, panelPorts, docker } = firewall;
  const locked = !isAdmin || busy || waiting;
  const panel = panelPorts.join(" e ");
  const closing = listening.filter(
    (item) => item.reachActive === "closed" && (asking !== "docker" || item.docker),
  );
  const askingText = {
    enable: {
      title: "Accendere il firewall?",
      description:
        "Passerà solo ciò che le regole consentono. Avrai un minuto per controllare e confermare, altrimenti si spegne da solo.",
      action: "Accendi",
    },
    disable: {
      title: "Spegnere il firewall?",
      description:
        "Ogni programma in ascolto tornerà raggiungibile da internet. Le regole restano salvate.",
      action: "Spegni",
    },
    docker: {
      title: "Proteggere anche i container?",
      description:
        "Le porte pubblicate da Docker seguiranno le regole di questa pagina. Avrai un minuto per controllare e confermare.",
      action: "Proteggi",
    },
  }[asking ?? "enable"];

  return (
    <div className="flex flex-col gap-4">
      {pending ? (
        <PendingBanner
          pending={pending}
          canConfirm={isAdmin}
          busy={busy}
          onConfirm={() => void run("confirm")}
          onCancel={() => void run("cancel")}
        />
      ) : null}
      {notice ? (
        <p role="status" className="text-sm">
          {notice}
        </p>
      ) : null}
      {failureText}

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {active ? (
              <ShieldCheckIcon className="size-4 text-emerald-600 dark:text-emerald-400" />
            ) : (
              <ShieldOffIcon className="size-4" />
            )}
            {active ? "Il firewall è acceso" : "Il firewall è spento"}
          </CardTitle>
          <CardDescription>
            {!active
              ? "Ogni programma in ascolto è raggiungibile da internet, salvo altri firewall."
              : firewall.defaultDeny
                ? "Passa solo ciò che le regole consentono."
                : `Passa tutto ciò che le regole non bloccano: l'impostazione di ${engineName(firewall)} è stata cambiata fuori da Nyra.`}
          </CardDescription>
          <CardAction>
            <Button
              variant={active ? "outline" : "default"}
              disabled={locked}
              onClick={() => setAsking(active ? "disable" : "enable")}
            >
              {active ? "Spegni" : "Accendi"}
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {docker.installed ? (
            <div className="flex items-start gap-3">
              <Switch
                id="fw-docker"
                checked={docker.enabled}
                disabled={locked || (!docker.ready && !docker.enabled)}
                onCheckedChange={(enabled) =>
                  // a firewall spento non si chiude niente: basta salvare la scelta
                  enabled && active ? setAsking("docker") : void run("docker", { enabled })
                }
              />
              <div className="flex flex-col gap-1">
                <Label htmlFor="fw-docker">Proteggi anche i container Docker</Label>
                <p className="text-xs text-muted-foreground">
                  {!docker.ready
                    ? "Serve nftables, che non è installato: finché manca, le porte dei container restano aperte."
                    : docker.enabled || !active
                      ? "Conta la porta pubblicata: con «8080:80» la regola è per la 8080. I container continuano a uscire su internet e a parlarsi tra loro."
                      : "Le porte pubblicate dai container sono aperte a tutti, qualunque cosa dicano le regole."}
                  {!active && docker.ready ? " Si attiva insieme al firewall." : ""}
                </p>
                {!docker.ready ? (
                  <Button
                    variant="outline"
                    size="sm"
                    className="self-start"
                    disabled={!isAdmin || busy}
                    onClick={() => void run("install")}
                  >
                    <DownloadIcon data-icon="inline-start" />
                    Installa nftables
                  </Button>
                ) : null}
              </div>
            </div>
          ) : null}
          <p className="text-xs text-muted-foreground">
            Se il tuo provider (Hetzner, AWS, OVH…) ha un firewall suo, vale anche quello: Nyra non
            lo vede e va configurato dal suo pannello.
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Regole</CardTitle>
          <CardDescription>
            Vale la prima che corrisponde.
            {active ? "" : " Avranno effetto quando accendi il firewall."}
          </CardDescription>
          <CardAction>
            <Button size="sm" disabled={locked} onClick={() => setDraft({})}>
              <PlusIcon data-icon="inline-start" />
              Aggiungi
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent>
          {rules.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nessuna regola.</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Azione</TableHead>
                  <TableHead>Porta</TableHead>
                  <TableHead>Da</TableHead>
                  <TableHead>Descrizione</TableHead>
                  <TableHead className="w-0">
                    <span className="sr-only">Comandi</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rules.map((rule) => (
                  <TableRow key={rule.id}>
                    {rule.custom ? (
                      <TableCell colSpan={3}>
                        <code className="text-xs">{rule.text}</code>
                      </TableCell>
                    ) : (
                      <>
                        <TableCell>
                          <Badge
                            variant={
                              rule.action === "allow" || rule.action === "limit"
                                ? "secondary"
                                : "destructive"
                            }
                          >
                            {ACTIONS[rule.action] ?? rule.action}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          {rule.ports ? rule.ports.replaceAll(":", "–") : "Tutte"}{" "}
                          <span className="text-xs text-muted-foreground">
                            {protocolLabel(rule.protocol)}
                          </span>
                        </TableCell>
                        <TableCell>{rule.source || "Chiunque"}</TableCell>
                      </>
                    )}
                    <TableCell className="whitespace-normal">
                      {rule.reserved
                        ? "Pannello di Nyra"
                        : rule.comment || (rule.custom ? "Aggiunta fuori da Nyra" : "—")}
                    </TableCell>
                    <TableCell className="text-right">
                      {rule.reserved ? (
                        <span
                          className="inline-flex items-center gap-1 text-xs text-muted-foreground"
                          title="Senza questa regola non entreresti più nel pannello"
                        >
                          <LockIcon className="size-3.5" />
                          Riservata
                        </span>
                      ) : (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`Elimina la regola ${rule.text}`}
                          disabled={locked}
                          onClick={() => setRemoving(rule)}
                        >
                          <Trash2Icon className="text-destructive" />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Porte in ascolto</CardTitle>
          <CardDescription>
            I programmi che accettano connessioni dalla rete. Quelli raggiungibili solo da questo
            server, come i database, non compaiono.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Porta</TableHead>
                <TableHead>Programma</TableHead>
                <TableHead>Da internet</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">Comandi</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {listening.map((item) => (
                <TableRow key={`${item.port}/${item.protocol}/${item.process}`}>
                  <TableCell>
                    {item.port}{" "}
                    <span className="text-xs text-muted-foreground">
                      {item.protocol.toUpperCase()}
                    </span>
                  </TableCell>
                  <TableCell>
                    {item.reserved
                      ? "Pannello di Nyra"
                      : item.process || "—"}
                    {item.docker ? (
                      <Badge variant="outline" className="ml-2">
                        Docker
                      </Badge>
                    ) : null}
                  </TableCell>
                  <TableCell className={cn("text-sm", REACH[item.reach].className)}>
                    {REACH[item.reach].label}
                    {item.reach === "open" && item.reachActive === "closed" ? (
                      <span className="block text-xs text-muted-foreground">
                        {active
                          ? "si chiude proteggendo i container"
                          : "si chiude accendendo il firewall"}
                      </span>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-right">
                    {item.reachActive === "closed" ? (
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={locked}
                        onClick={() =>
                          setDraft({
                            ports: String(item.port),
                            protocol: item.protocol,
                            comment: item.process,
                          })
                        }
                      >
                        Apri
                      </Button>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {draft ? (
        <FirewallRuleDialog
          draft={draft}
          panelPorts={panelPorts}
          active={active}
          limits={firewall.engine === "ufw"}
          onSubmit={(payload) => send("rule-add", payload)}
          onClose={() => setDraft(null)}
        />
      ) : null}

      <AlertDialog open={asking !== null} onOpenChange={(open) => !open && setAsking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {askingText.title}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {askingText.description}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {asking === "enable" || asking === "docker" ? (
            <div className="flex flex-col gap-3 text-sm">
              <div className={asking === "docker" ? "hidden" : undefined}>
                <p className="font-medium">Si aprono da sole</p>
                <p className="text-muted-foreground">
                  {[
                    `${panel} (pannello di Nyra)`,
                    ...automatic.map((item) => `${item.port} (${item.label})`),
                  ].join(", ")}
                </p>
              </div>
              <div>
                <p className="font-medium">Verranno chiuse</p>
                <p className="text-muted-foreground">
                  {closing.length > 0
                    ? `${closing.map((item) => `${item.port}/${item.protocol.toUpperCase()}${item.process ? ` (${item.process})` : ""}`).join(", ")}. Per tenerne una aperta, annulla e usa «Apri».`
                    : "Nessuna di quelle in uso adesso."}
                </p>
              </div>
            </div>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant={asking === "disable" ? "destructive" : "default"}
              onClick={() =>
                asking && void run(asking, asking === "docker" ? { enabled: true } : undefined)
              }
            >
              {askingText.action}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare la regola?</AlertDialogTitle>
            <AlertDialogDescription>
              <code>{removing?.text}</code>
              {active && removing && (removing.custom || ["allow", "limit"].includes(removing.action))
                ? " — può chiudere un accesso: avrai un minuto per confermare."
                : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => removing && void run("rule-remove", { id: removing.id })}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
