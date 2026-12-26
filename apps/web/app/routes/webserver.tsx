import { useEffect, useRef, useState } from "react";
import { Link, useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import {
  GlobeIcon,
  LockIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  PowerIcon,
  PowerOffIcon,
  RefreshCwIcon,
  RotateCwIcon,
  ScrollTextIcon,
  ServerIcon,
  SettingsIcon,
  Trash2Icon,
} from "lucide-react";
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
import { Checkbox } from "~/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs";
import { JobLogDialog } from "~/components/job-log-dialog";
import { apiFetch } from "~/lib/api";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/webserver";

// Tipi speculari a @nyra/protocol (sites.ts): duplicati qui per non
// trascinare zod nel bundle client, come nelle altre pagine.
type SiteKind = "static" | "php" | "node" | "proxy";
/** "failed": l'app si è fermata e Nyra la sta riavviando. */
type SiteAppState = "active" | "inactive" | "failed" | "unknown";
type SiteEngine = "nginx" | "apache" | "openlitespeed";
type SiteSslMode = "none" | "letsencrypt" | "manual";

type SiteSsl = {
  mode: SiteSslMode;
  certPath: string | null;
  keyPath: string | null;
  redirectHttp: boolean;
  letsencryptEmail: string | null;
};

type Site = {
  domain: string;
  aliases: string[];
  kind: SiteKind;
  phpVersion: string | null;
  proxyPort: number | null;
  nodeVersion: string | null;
  startCommand: string | null;
  engine: SiteEngine;
  ssl: SiteSsl;
  certificateReady: boolean;
  root: string;
  enabled: boolean;
  appState: SiteAppState | null;
  createdAt: string;
};

/** nginx riceve sempre le richieste; gli altri stanno dietro. */
const ENGINES: Array<{ value: SiteEngine; label: string; hint: string }> = [
  {
    value: "nginx",
    label: "Solo nginx",
    hint: "Il più leggero. I file .htaccess vengono ignorati.",
  },
  {
    value: "apache",
    label: "nginx + Apache",
    hint: "Per i siti che usano i file .htaccess: le modifiche valgono subito.",
  },
  {
    value: "openlitespeed",
    label: "nginx + OpenLiteSpeed",
    hint: "Dei file .htaccess legge solo le regole di riscrittura, e solo all'avvio: dopo una modifica riavvialo dall'App Store.",
  },
];

const DOMAIN_PATTERN =
  "[a-z0-9]([a-z0-9\\-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9\\-]*[a-z0-9])?)*";

const MAX_ALIASES = 10;

const splitAliases = (text: string) => text.split(/[\s,]+/).filter((alias) => alias.length > 0);

/** Cosa non va negli alias, con le stesse regole dell'agent; "" se sono a posto. */
function aliasesProblem(text: string): string {
  const aliases = splitAliases(text);
  const wrong = aliases.find((alias) => !new RegExp(`^(?:${DOMAIN_PATTERN})$`).test(alias));
  if (wrong) return `"${wrong}" non è un dominio valido: usa solo minuscole, numeri, - e punti.`;
  if (aliases.length > MAX_ALIASES) return `Puoi indicare al massimo ${MAX_ALIASES} alias.`;
  return "";
}

export async function clientLoader() {
  const response = await apiFetch("/api/sites");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      sites: [] as Site[],
      supported: false,
      message: null as string | null,
      phpVersions: [] as string[],
      nodeVersions: [] as string[],
      engines: [] as SiteEngine[],
      error: body?.error ?? `impossibile leggere i siti (HTTP ${response.status})`,
    };
  }
  const data = (await response.json()) as {
    supported: boolean;
    message: string | null;
    sites: Site[];
    phpVersions: string[];
    nodeVersions: string[];
    engines: SiteEngine[];
  };
  return { ...data, error: null };
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");
  const domain = String(formData.get("domain") ?? "").trim();
  if (!domain) return { error: "il dominio è obbligatorio" };

  const post = async (path: string, body: unknown) => {
    const response = await apiFetch(path, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    });
    const parsed = (await response.json().catch(() => null)) as
      | { warning?: string | null; jobId?: string; error?: string }
      | null;
    if (!response.ok) {
      return { error: parsed?.error ?? `operazione fallita (HTTP ${response.status})` };
    }
    return {
      ok: true as const,
      warning: parsed?.warning ?? null,
      jobId: parsed?.jobId ?? null,
      error: null,
    };
  };

  switch (intent) {
    case "create":
    case "update": {
      const kind = String(formData.get("kind") ?? "static") as SiteKind;
      const aliases = splitAliases(String(formData.get("aliases") ?? ""));
      const sslMode = String(formData.get("sslMode") ?? "none") as SiteSslMode;
      const certPath = String(formData.get("certPath") ?? "").trim();
      const keyPath = String(formData.get("keyPath") ?? "").trim();
      const letsencryptEmail = String(formData.get("letsencryptEmail") ?? "").trim();
      return post(`/api/sites/${intent}`, {
        domain,
        aliases,
        kind,
        phpVersion: kind === "php" ? String(formData.get("phpVersion") ?? "") : null,
        proxyPort: kind === "proxy" ? Number(formData.get("proxyPort") ?? 0) : null,
        nodeVersion: kind === "node" ? String(formData.get("nodeVersion") ?? "") : null,
        startCommand: kind === "node" ? String(formData.get("startCommand") ?? "").trim() : null,
        engine: !usesEngine(kind) ? "nginx" : String(formData.get("engine") ?? "nginx"),
        ssl: {
          mode: sslMode,
          certPath: sslMode === "manual" && certPath ? certPath : null,
          keyPath: sslMode === "manual" && keyPath ? keyPath : null,
          redirectHttp: formData.get("redirectHttp") != null,
          letsencryptEmail: letsencryptEmail || null,
        },
      });
    }
    case "ssl-issue": {
      const email = String(formData.get("email") ?? "").trim();
      return post("/api/sites/ssl-issue", { domain, email: email || null });
    }
    case "toggle":
      return post("/api/sites/toggle", {
        domain,
        enabled: formData.get("enabled") === "true",
      });
    case "restart":
      return post("/api/sites/restart", { domain });
    case "delete":
      return post("/api/sites/delete", { domain });
    default:
      return { error: "azione sconosciuta" };
  }
}

/** Apache e OpenLiteSpeed servono file e PHP: le app hanno già il loro server. */
function usesEngine(kind: SiteKind): boolean {
  return kind === "static" || kind === "php";
}

function kindBadge(site: Site): string {
  if (site.kind === "php") return `PHP ${site.phpVersion}`;
  if (site.kind === "node") return `Node.js ${site.nodeVersion}`;
  if (site.kind === "proxy") return `Proxy → 127.0.0.1:${site.proxyPort}`;
  return "Statico";
}

function AppLogsDialog({ domain, onClose }: { domain: string | null; onClose: () => void }) {
  const [logs, setLogs] = useState<string | null>(null);

  useEffect(() => {
    setLogs(null);
    if (!domain) return;
    let cancelled = false;
    void (async () => {
      let text: string;
      try {
        const response = await apiFetch(
          `/api/sites/logs?domain=${encodeURIComponent(domain)}&tail=500`,
        );
        const body = (await response.json()) as { logs?: string; error?: string };
        text = response.ok ? (body.logs ?? "") : `errore: ${body.error ?? response.status}`;
      } catch {
        text = "errore di rete durante la lettura dei log";
      }
      if (!cancelled) setLogs(text);
    })();
    return () => {
      cancelled = true;
    };
  }, [domain]);

  return (
    <Dialog open={domain !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>Log dell&apos;app — {domain}</DialogTitle>
          <DialogDescription>Ultime 500 righe.</DialogDescription>
        </DialogHeader>
        <pre className="max-h-96 min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap">
          {logs ?? "Caricamento…"}
        </pre>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Chiudi
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export default function Webserver({ loaderData }: Route.ComponentProps) {
  const { sites, supported, message, phpVersions, nodeVersions, engines, error } = loaderData;

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";

  const saveFetcher = useFetcher<typeof clientAction>();
  const toggleFetcher = useFetcher<typeof clientAction>();
  const deleteFetcher = useFetcher<typeof clientAction>();
  const sslFetcher = useFetcher<typeof clientAction>();
  const revalidator = useRevalidator();

  // editor: null = chiuso, "new" = nuovo sito, altrimenti il sito da modificare
  const [editorSite, setEditorSite] = useState<Site | "new" | null>(null);
  const [editorTab, setEditorTab] = useState("general");
  const [editorKind, setEditorKind] = useState<SiteKind>("static");
  const [editorEngine, setEditorEngine] = useState<SiteEngine>("nginx");
  const [editorPhp, setEditorPhp] = useState("");
  const [editorNode, setEditorNode] = useState("");
  const [editorProxyPort, setEditorProxyPort] = useState("");
  const [editorSslMode, setEditorSslMode] = useState<SiteSslMode>("none");
  const [editorLeEmail, setEditorLeEmail] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<Site | null>(null);
  const [logsSite, setLogsSite] = useState<Site | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobTitle, setJobTitle] = useState("");
  const [jobDialogOpen, setJobDialogOpen] = useState(false);
  const seenJobIdRef = useRef<string | null>(null);

  const isNewSite = editorSite === "new";
  const editing = editorSite !== null && editorSite !== "new" ? editorSite : null;

  const openEditor = (site: Site | "new") => {
    setEditorTab("general");
    setEditorKind(site === "new" ? "static" : site.kind);
    setEditorEngine(site === "new" ? "nginx" : site.engine);
    setEditorPhp((site === "new" ? null : site.phpVersion) ?? phpVersions[0] ?? "");
    setEditorNode((site === "new" ? null : site.nodeVersion) ?? nodeVersions[0] ?? "");
    setEditorProxyPort(site === "new" ? "" : String(site.proxyPort ?? ""));
    setEditorSslMode(site === "new" ? "none" : site.ssl.mode);
    setEditorLeEmail(site === "new" ? "" : (site.ssl.letsencryptEmail ?? ""));
    setEditorSite(site);
  };

  // un server o un PHP tolto nel frattempo resta visibile, ma non si può scegliere
  const phpOptions = [...new Set([...phpVersions, ...(editorPhp ? [editorPhp] : [])])];
  const nodeOptions = [...new Set([...nodeVersions, ...(editorNode ? [editorNode] : [])])];
  const engineInstalled = (engine: SiteEngine) => engine === "nginx" || engines.includes(engine);
  const engineMissing = usesEngine(editorKind) && ENGINES.some((item) => !engineInstalled(item.value));

  useEffect(() => {
    if (saveFetcher.state === "idle" && saveFetcher.data && !saveFetcher.data.error) {
      setEditorSite(null);
      revalidator.revalidate();
    }
    // revalidator è stabile tra i render
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [saveFetcher.state, saveFetcher.data]);

  // l'emissione del certificato è un job asincrono: appena parte si apre il
  // dialog con il log (stesso pattern dei job compose/pkg)
  useEffect(() => {
    const data = sslFetcher.data;
    const newJobId = data && "jobId" in data ? data.jobId : null;
    if (sslFetcher.state === "idle" && newJobId && newJobId !== seenJobIdRef.current) {
      seenJobIdRef.current = newJobId;
      setJobId(newJobId);
      setJobDialogOpen(true);
    }
  }, [sslFetcher.state, sslFetcher.data]);

  const issueCertificate = (domain: string) => {
    setJobTitle(`Certificato Let's Encrypt — ${domain}`);
    sslFetcher.submit(
      { intent: "ssl-issue", domain, email: editorLeEmail.trim() },
      { method: "post" },
    );
  };

  const bannerError =
    error ??
    toggleFetcher.data?.error ??
    deleteFetcher.data?.error ??
    sslFetcher.data?.error ??
    null;

  // warning dell'agent (es. nginx fermo): la mutazione è riuscita comunque
  // e resta visibile fino all'operazione successiva
  const [warning, setWarning] = useState<string | null>(null);
  const showWarning = (data: typeof saveFetcher.data) => {
    if (data) setWarning("warning" in data ? (data.warning ?? null) : null);
  };
  useEffect(() => showWarning(saveFetcher.data), [saveFetcher.data]);
  useEffect(() => showWarning(toggleFetcher.data), [toggleFetcher.data]);
  useEffect(() => showWarning(deleteFetcher.data), [deleteFetcher.data]);

  const busy = toggleFetcher.state !== "idle" || deleteFetcher.state !== "idle";

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">Siti web</h1>
        <div className="ml-auto flex items-center gap-2">
          <Button size="sm" disabled={!isAdmin || !supported} onClick={() => openEditor("new")}>
            <PlusIcon data-icon="inline-start" />
            Nuovo sito
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={() => revalidator.revalidate()}
            disabled={revalidator.state !== "idle"}
          >
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </div>
      </div>

      {bannerError ? (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm whitespace-pre-wrap text-destructive">
          {bannerError}
        </div>
      ) : null}

      {warning ? (
        <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm whitespace-pre-wrap text-amber-700 dark:text-amber-400">
          {warning}
        </div>
      ) : null}

      {!supported && message ? (
        <div className="rounded-lg border px-4 py-3 text-sm text-muted-foreground">
          {message}{" "}
          <Link to="/apps" className="font-medium underline underline-offset-4">
            Vai all&apos;App Store
          </Link>
        </div>
      ) : null}

      {sites.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <GlobeIcon />
            </EmptyMedia>
            <EmptyTitle>Nessun sito configurato</EmptyTitle>
            <EmptyDescription>
              Crea un sito statico, PHP, Node.js oppure un reverse proxy verso un&apos;app locale. Per
              quelli statici e PHP scegli se usare solo nginx o metterci dietro Apache o
              OpenLiteSpeed.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Dominio</TableHead>
                <TableHead>Tipo</TableHead>
                <TableHead>SSL</TableHead>
                <TableHead className="hidden md:table-cell">Document root</TableHead>
                <TableHead>Stato</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {sites.map((site) => (
                <TableRow key={site.domain}>
                  <TableCell>
                    <div className="font-medium">{site.domain}</div>
                    {site.aliases.length > 0 ? (
                      <div className="text-xs text-muted-foreground">
                        {site.aliases.join(", ")}
                      </div>
                    ) : null}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap gap-1">
                      <Badge variant="outline">{kindBadge(site)}</Badge>
                      {site.engine !== "nginx" ? (
                        <Badge variant="secondary">
                          {ENGINES.find((item) => item.value === site.engine)?.label}
                        </Badge>
                      ) : null}
                    </div>
                  </TableCell>
                  <TableCell>
                    {site.certificateReady ? (
                      <Badge
                        variant="secondary"
                        className="text-emerald-600 dark:text-emerald-400"
                      >
                        HTTPS
                      </Badge>
                    ) : site.ssl.mode !== "none" ? (
                      <Badge
                        variant="outline"
                        className="text-amber-600 dark:text-amber-400"
                      >
                        cert mancante
                      </Badge>
                    ) : (
                      <Badge variant="outline">HTTP</Badge>
                    )}
                  </TableCell>
                  <TableCell className="hidden font-mono text-xs text-muted-foreground md:table-cell">
                    {site.kind === "proxy" ? "—" : site.root}
                  </TableCell>
                  <TableCell>
                    {site.appState && site.appState !== "active" ? (
                      <Badge variant="destructive">
                        {site.appState === "failed" ? "app in errore" : "app ferma"}
                      </Badge>
                    ) : site.enabled ? (
                      <Badge
                        variant="secondary"
                        className="text-emerald-600 dark:text-emerald-400"
                      >
                        attivo
                      </Badge>
                    ) : (
                      <Badge variant="outline">disabilitato</Badge>
                    )}
                  </TableCell>
                  <TableCell>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon" className="size-8">
                          <MoreHorizontalIcon />
                          <span className="sr-only">Azioni per {site.domain}</span>
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem
                          disabled={!canOperate || busy}
                          onSelect={() =>
                            toggleFetcher.submit(
                              {
                                intent: "toggle",
                                domain: site.domain,
                                enabled: String(!site.enabled),
                              },
                              { method: "post" },
                            )
                          }
                        >
                          {site.enabled ? <PowerOffIcon /> : <PowerIcon />}
                          {site.enabled ? "Disabilita" : "Abilita"}
                        </DropdownMenuItem>
                        {site.kind === "node" ? (
                          <>
                            <DropdownMenuItem
                              disabled={!canOperate || busy || !site.enabled}
                              onSelect={() =>
                                toggleFetcher.submit(
                                  { intent: "restart", domain: site.domain },
                                  { method: "post" },
                                )
                              }
                            >
                              <RotateCwIcon />
                              Riavvia app
                            </DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => setLogsSite(site)}>
                              <ScrollTextIcon />
                              Log dell&apos;app
                            </DropdownMenuItem>
                          </>
                        ) : null}
                        <DropdownMenuItem
                          disabled={!isAdmin}
                          onSelect={() => openEditor(site)}
                        >
                          <PencilIcon />
                          Modifica
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          disabled={!isAdmin || busy}
                          onSelect={() => setDeleteTarget(site)}
                        >
                          <Trash2Icon />
                          Elimina
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog
        open={editorSite !== null}
        onOpenChange={(open) => {
          if (!open) setEditorSite(null);
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <saveFetcher.Form method="post" className="contents">
            <DialogHeader>
              <DialogTitle>
                {isNewSite ? "Nuovo sito" : `Modifica — ${editing?.domain}`}
              </DialogTitle>
              <DialogDescription>
                La configurazione viene generata, verificata e ricaricata automaticamente.
              </DialogDescription>
            </DialogHeader>
            <input type="hidden" name="intent" value={isNewSite ? "create" : "update"} />

            <Tabs
              orientation="vertical"
              value={editorTab}
              onValueChange={setEditorTab}
              className="min-h-72"
            >
              <TabsList className="w-40 shrink-0">
                <TabsTrigger value="general">
                  <SettingsIcon />
                  Generale
                </TabsTrigger>
                <TabsTrigger value="backend">
                  <ServerIcon />
                  Servito da
                </TabsTrigger>
                <TabsTrigger value="ssl">
                  <LockIcon />
                  SSL
                </TabsTrigger>
              </TabsList>

              {/* forceMount + hidden: i campi dei tab inattivi restano montati,
                  così il submit invia sempre il form completo */}
              <TabsContent
                value="general"
                forceMount
                className="flex flex-col gap-4 data-[state=inactive]:hidden"
              >
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-domain">Dominio</Label>
                  {isNewSite ? (
                    <Input
                      id="site-domain"
                      name="domain"
                      autoComplete="off"
                      placeholder="es. miosito.it (minuscole, numeri, - e .)"
                      pattern={DOMAIN_PATTERN}
                      required
                      onInvalid={() => setEditorTab("general")}
                    />
                  ) : (
                    <>
                      <Input id="site-domain" value={editing?.domain ?? ""} disabled />
                      <input type="hidden" name="domain" value={editing?.domain ?? ""} />
                    </>
                  )}
                </div>
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-aliases">Alias (opzionali, separati da spazi)</Label>
                  <Input
                    id="site-aliases"
                    name="aliases"
                    autoComplete="off"
                    placeholder="es. www.miosito.it"
                    defaultValue={editing?.aliases.join(" ") ?? ""}
                    onChange={(event) =>
                      event.target.setCustomValidity(aliasesProblem(event.target.value))
                    }
                    onInvalid={() => setEditorTab("general")}
                  />
                </div>
                {editing ? (
                  <div className="flex flex-col gap-1 text-xs text-muted-foreground">
                    <span>Document root:</span>
                    <span className="font-mono">{editing.root}</span>
                  </div>
                ) : null}
              </TabsContent>

              <TabsContent
                value="backend"
                forceMount
                className="flex flex-col gap-4 data-[state=inactive]:hidden"
              >
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-kind">Tipo di sito</Label>
                  <Select
                    name="kind"
                    value={editorKind}
                    onValueChange={(value) => setEditorKind(value as SiteKind)}
                  >
                    <SelectTrigger id="site-kind" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="static">Statico (solo file)</SelectItem>
                        <SelectItem value="php">PHP (FPM)</SelectItem>
                        <SelectItem value="node">Node.js</SelectItem>
                        <SelectItem value="proxy">Reverse proxy</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                {usesEngine(editorKind) ? (
                  <div className="flex flex-col gap-2">
                    <Label htmlFor="site-engine">Web server</Label>
                    <Select
                      name="engine"
                      value={editorEngine}
                      onValueChange={(value) => setEditorEngine(value as SiteEngine)}
                    >
                      <SelectTrigger id="site-engine" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {ENGINES.map((item) => (
                            <SelectItem
                              key={item.value}
                              value={item.value}
                              disabled={!engineInstalled(item.value)}
                            >
                              {item.label}
                              {engineInstalled(item.value) ? "" : " (non installato)"}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <p className="text-xs text-muted-foreground">
                      {ENGINES.find((item) => item.value === editorEngine)?.hint}
                      {engineMissing ? (
                        <>
                          {" "}
                          Apache e OpenLiteSpeed si installano dall&apos;
                          <Link to="/apps" className="font-medium underline underline-offset-4">
                            App Store
                          </Link>
                          .
                        </>
                      ) : null}
                    </p>
                  </div>
                ) : null}
                {editorKind === "php" ? (
                  <div className="flex flex-col gap-2">
                    <Label htmlFor="site-php">Versione PHP</Label>
                    {/* il campo obbligatorio è il select nascosto di Radix, senza onInvalid proprio */}
                    <div onInvalidCapture={() => setEditorTab("backend")}>
                      <Select
                        name="phpVersion"
                        value={editorPhp}
                        onValueChange={(value) => setEditorPhp(value)}
                        required
                      >
                        <SelectTrigger id="site-php" className="w-full">
                          <SelectValue placeholder="Nessuna versione installata" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {phpOptions.length === 0 ? (
                              <SelectItem value="none" disabled>
                                Nessuna versione installata
                              </SelectItem>
                            ) : null}
                            {phpOptions.map((version) => (
                              <SelectItem key={version} value={version}>
                                PHP {version}
                                {phpVersions.includes(version) ? "" : " (non installato)"}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </div>
                    <p className="text-xs text-muted-foreground">
                      Altre versioni si installano dall&apos;
                      <Link to="/apps" className="font-medium underline underline-offset-4">
                        App Store
                      </Link>
                      .
                    </p>
                  </div>
                ) : null}
                {editorKind === "node" ? (
                  <>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-node">Versione Node.js</Label>
                      {/* il campo obbligatorio è il select nascosto di Radix, senza onInvalid proprio */}
                      <div onInvalidCapture={() => setEditorTab("backend")}>
                        <Select
                          name="nodeVersion"
                          value={editorNode}
                          onValueChange={(value) => setEditorNode(value)}
                          required
                        >
                          <SelectTrigger id="site-node" className="w-full">
                            <SelectValue placeholder="Nessuna versione installata" />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectGroup>
                              {nodeOptions.length === 0 ? (
                                <SelectItem value="none" disabled>
                                  Nessuna versione installata
                                </SelectItem>
                              ) : null}
                              {nodeOptions.map((version) => (
                                <SelectItem key={version} value={version}>
                                  Node.js {version}
                                  {nodeVersions.includes(version) ? "" : " (non installato)"}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </div>
                      <p className="text-xs text-muted-foreground">
                        Altre versioni si installano dall&apos;
                        <Link to="/apps" className="font-medium underline underline-offset-4">
                          App Store
                        </Link>
                        .
                      </p>
                    </div>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-command">Comando di avvio</Label>
                      <Input
                        id="site-command"
                        name="startCommand"
                        autoComplete="off"
                        spellCheck={false}
                        className="font-mono"
                        maxLength={1000}
                        defaultValue={editing?.startCommand ?? "node server.js"}
                        pattern=".*\S.*"
                        required
                        onInvalid={() => setEditorTab("backend")}
                      />
                      <p className="text-xs text-muted-foreground">
                        Parte nella cartella del sito. Per installare anche le dipendenze a ogni
                        avvio: <code>npm install &amp;&amp; npm start</code>.
                      </p>
                      <p className="text-xs text-muted-foreground">
                        L&apos;app deve ascoltare sulla porta <code>PORT</code> e
                        sull&apos;indirizzo <code>HOST</code>, che riceve da Nyra
                        {editing?.kind === "node" ? ` (porta ${editing.proxyPort})` : ""}. Password e
                        chiavi vanno in un file <code>.env</code> del sito, non nel comando.
                      </p>
                    </div>
                  </>
                ) : null}
                {editorKind === "proxy" ? (
                  <>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-port">Porta dell&apos;app (su 127.0.0.1)</Label>
                      <Input
                        id="site-port"
                        name="proxyPort"
                        type="number"
                        min={1}
                        max={65535}
                        placeholder="es. 3000"
                        value={editorProxyPort}
                        onChange={(event) => setEditorProxyPort(event.target.value)}
                        required
                        onInvalid={() => setEditorTab("backend")}
                      />
                      <p className="text-xs text-muted-foreground">
                        Per un&apos;app già in ascolto su questo server, che Nyra non avvia né controlla.
                      </p>
                    </div>
                  </>
                ) : null}
              </TabsContent>

              <TabsContent
                value="ssl"
                forceMount
                className="flex flex-col gap-4 data-[state=inactive]:hidden"
              >
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-ssl-mode">Certificato</Label>
                  <Select
                    name="sslMode"
                    value={editorSslMode}
                    onValueChange={(value) =>
                      setEditorSslMode(value as SiteSslMode)
                    }
                  >
                    <SelectTrigger id="site-ssl-mode" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="none">Nessuno (solo HTTP)</SelectItem>
                        <SelectItem value="letsencrypt">Let&apos;s Encrypt</SelectItem>
                        <SelectItem value="manual">Manuale (percorsi cert/chiave)</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                {editorSslMode === "letsencrypt" ? (
                  <>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-le-email">Email (avvisi di scadenza)</Label>
                      <Input
                        id="site-le-email"
                        name="letsencryptEmail"
                        type="email"
                        autoComplete="off"
                        placeholder="opzionale"
                        value={editorLeEmail}
                        onChange={(event) => setEditorLeEmail(event.target.value)}
                      />
                    </div>
                    {editing ? (
                      <div className="flex items-center gap-3">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={
                            !isAdmin || !editing.enabled || sslFetcher.state !== "idle"
                          }
                          onClick={() => issueCertificate(editing.domain)}
                        >
                          <LockIcon data-icon="inline-start" />
                          {editing.certificateReady
                            ? "Rinnova certificato"
                            : "Emetti certificato"}
                        </Button>
                        {editing.certificateReady ? (
                          <Badge
                            variant="secondary"
                            className="text-emerald-600 dark:text-emerald-400"
                          >
                            certificato presente
                          </Badge>
                        ) : (
                          <Badge variant="outline">certificato non ancora emesso</Badge>
                        )}
                      </div>
                    ) : null}
                    <p className="text-xs text-muted-foreground">
                      {editing
                        ? editing.enabled
                          ? "Il dominio deve puntare a questo server ed essere raggiungibile sulla porta 80 (validazione webroot)."
                          : "Abilita il sito prima di emettere il certificato: la validazione passa dalla porta 80."
                        : "Crea prima il sito, poi torna qui per emettere il certificato."}
                    </p>
                  </>
                ) : null}

                {editorSslMode === "manual" ? (
                  <>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-cert">Percorso certificato (fullchain)</Label>
                      <Input
                        id="site-cert"
                        name="certPath"
                        autoComplete="off"
                        placeholder="/percorso/fullchain.pem"
                        defaultValue={
                          editing?.ssl.mode === "manual" ? (editing.ssl.certPath ?? "") : ""
                        }
                        required
                        onInvalid={() => setEditorTab("ssl")}
                      />
                    </div>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-key">Percorso chiave privata</Label>
                      <Input
                        id="site-key"
                        name="keyPath"
                        autoComplete="off"
                        placeholder="/percorso/privkey.pem"
                        defaultValue={
                          editing?.ssl.mode === "manual" ? (editing.ssl.keyPath ?? "") : ""
                        }
                        required
                        onInvalid={() => setEditorTab("ssl")}
                      />
                    </div>
                  </>
                ) : null}

                {editorSslMode !== "none" ? (
                  <div className="flex items-center gap-2">
                    <Checkbox
                      id="site-redirect"
                      name="redirectHttp"
                      defaultChecked={editing ? editing.ssl.redirectHttp : true}
                    />
                    <Label htmlFor="site-redirect" className="font-normal">
                      Reindirizza HTTP su HTTPS (quando il certificato è attivo)
                    </Label>
                  </div>
                ) : null}
              </TabsContent>
            </Tabs>

            {saveFetcher.data?.error ? (
              <p className="text-sm whitespace-pre-wrap text-destructive">
                {saveFetcher.data.error}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditorSite(null)}>
                Annulla
              </Button>
              <Button type="submit" disabled={!isAdmin || saveFetcher.state !== "idle"}>
                {saveFetcher.state !== "idle"
                  ? "Salvataggio…"
                  : isNewSite
                    ? "Crea sito"
                    : "Salva"}
              </Button>
            </DialogFooter>
          </saveFetcher.Form>
        </DialogContent>
      </Dialog>

      <JobLogDialog
        open={jobDialogOpen}
        onOpenChange={setJobDialogOpen}
        jobId={jobId}
        title={jobTitle}
        pollPath="/api/sites/job"
        onSettled={() => revalidator.revalidate()}
      />

      <AppLogsDialog domain={logsSite?.domain ?? null} onClose={() => setLogsSite(null)} />

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare {deleteTarget?.domain}?</AlertDialogTitle>
            <AlertDialogDescription>
              {deleteTarget?.kind === "node" ? "L'app viene fermata. " : ""}
              Il vhost nginx viene rimosso e la configurazione ricaricata. La
              document root e i file del sito restano sul filesystem.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleteTarget) {
                  deleteFetcher.submit(
                    { intent: "delete", domain: deleteTarget.domain },
                    { method: "post" },
                  );
                  setDeleteTarget(null);
                }
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
