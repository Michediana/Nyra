import { useState } from "react";
import {
  Link,
  useNavigate,
  useRevalidator,
  useRouteLoaderData,
  useSearchParams,
  type ShouldRevalidateFunctionArgs,
} from "react-router";
import {
  ArchiveIcon,
  ArrowLeftIcon,
  ChartLineIcon,
  ClockIcon,
  DatabaseIcon,
  ExternalLinkIcon,
  FileCodeIcon,
  FolderIcon,
  FolderUpIcon,
  GaugeIcon,
  GitBranchIcon,
  GlobeIcon,
  HexagonIcon,
  LayersIcon,
  LockIcon,
  NewspaperIcon,
  PackageIcon,
  RotateCwIcon,
  ScrollTextIcon,
  SettingsIcon,
  ShieldIcon,
  SquareTerminalIcon,
  TerminalIcon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
import { ScrollTabsList } from "~/components/scroll-tabs-list";
import {
  BackendFields,
  ServingFields,
  backendSettings,
  backendValid,
  initialBackend,
} from "~/components/site-backend-fields";
import { SiteApp } from "~/components/site-app";
import { SiteBackups } from "~/components/site-backups";
import { SiteCaGuide } from "~/components/site-ca-guide";
import { SiteCache } from "~/components/site-cache";
import { SiteComposer } from "~/components/site-composer";
import { SiteConfig } from "~/components/site-config";
import { SiteCron } from "~/components/site-cron";
import { SiteDatabases } from "~/components/site-databases";
import { NginxPending } from "~/components/nginx-pending";
import { SiteDeleteDialog } from "~/components/site-delete-dialog";
import { SiteGitTab } from "~/components/site-git";
import { SitePhp } from "~/components/site-php";
import { SiteLaravel, useLaravel } from "~/components/site-laravel";
import { SiteLogs } from "~/components/site-logs";
import { SiteSftp } from "~/components/site-sftp";
import { SiteSsh } from "~/components/site-ssh";
import { SiteStats } from "~/components/site-stats";
import { SiteWaf } from "~/components/site-waf";
import { SiteWordPress } from "~/components/site-wordpress";
import { SiteSslBadge } from "~/components/site-ssl-badge";
import { SiteSwitch } from "~/components/site-switch";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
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
import { Tabs, TabsContent, TabsTrigger } from "~/components/ui/tabs";
import { Textarea } from "~/components/ui/textarea";
import { WebTerminal } from "~/components/web-terminal";
import {
  certificateDays,
  domainsProblem,
  kindLabel,
  loadSites,
  parseDomains,
  post,
  saveSite,
  siteFilesUrl,
  restartable,
  siteSettings,
  siteUrl,
  usesEngine,
  type PostResult,
  type Site,
  type SiteOptions,
  type SiteSettings,
  type SiteSslMode,
} from "~/lib/sites";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/webserver.site";

export async function clientLoader({ params }: Route.ClientLoaderArgs) {
  const { sites, error, nginxPending, phpVersions, lsphpVersions, frankenphpVersions, nodeVersions, engines } = await loadSites();
  return {
    site: sites.find((site) => site.domain === params.domain) ?? null,
    sites,
    options: { phpVersions, lsphpVersions, frankenphpVersions, nodeVersions, engines },
    nginxPending,
    error,
  };
}

/** Cambiare scheda cambia solo l'indirizzo: i dati sono gli stessi. */
export function shouldRevalidate({
  currentUrl,
  nextUrl,
  defaultShouldRevalidate,
}: ShouldRevalidateFunctionArgs) {
  const onlyTab = currentUrl.pathname === nextUrl.pathname && currentUrl.search !== nextUrl.search;
  return onlyTab ? false : defaultShouldRevalidate;
}

/** Salva solo i campi indicati: gli altri restano come sono sul server. */
type Save = (change: Partial<SiteSettings>) => Promise<PostResult>;

function BackLink() {
  return (
    <Link
      to="/webserver"
      className="flex items-center gap-1 self-start text-sm text-muted-foreground hover:text-foreground"
    >
      <ArrowLeftIcon className="size-4" />
      Tutti i siti
    </Link>
  );
}

function SaveFooter({
  busy,
  disabled,
  result,
}: {
  busy: boolean;
  disabled: boolean;
  result: PostResult | null;
}) {
  return (
    <CardFooter className="flex flex-wrap items-center gap-3">
      <Button type="submit" disabled={disabled || busy}>
        {busy ? "Salvo…" : "Salva"}
      </Button>
      {result?.error ? (
        <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
          {result.error}
        </p>
      ) : result && !busy ? (
        <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
          Salvato.{result.warning ? ` ${result.warning}` : ""}
        </p>
      ) : null}
    </CardFooter>
  );
}

/** Invio di una scheda, con il suo esito. */
function useSave(save: Save) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);
  const send = async (change: Partial<SiteSettings>) => {
    setBusy(true);
    const next = await save(change);
    setResult(next);
    setBusy(false);
    return next;
  };
  return { busy, result, send };
}

function GeneralCard({
  site,
  options,
  isAdmin,
  save,
}: {
  site: Site;
  options: SiteOptions;
  isAdmin: boolean;
  save: Save;
}) {
  const [aliasText, setAliasText] = useState(site.aliases.join("\n"));
  const [backend, setBackend] = useState(() => initialBackend(options, site));
  const { busy, result, send } = useSave(save);
  const aliases = parseDomains(aliasText).filter((alias) => alias !== site.domain);
  const problem = domainsProblem([], aliases);

  return (
    <Card>
      <form
        className="contents"
        onSubmit={(event) => {
          event.preventDefault();
          void send({ aliases, ...backendSettings(backend) });
        }}
      >
        <CardHeader>
          <CardTitle>Generale</CardTitle>
          <CardDescription>
            {site.kind === "proxy" ? null : (
              <>
                Cartella del sito: <span className="font-mono break-all">{site.root}</span>
              </>
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <fieldset disabled={!isAdmin || busy} className="flex min-w-0 flex-col gap-5">
            <div className="flex flex-col gap-2">
              <Label htmlFor="site-aliases">Altri domini, uno per riga</Label>
              <Textarea
                id="site-aliases"
                autoComplete="off"
                spellCheck={false}
                placeholder={`www.${site.domain}`}
                value={aliasText}
                onChange={(event) => setAliasText(event.target.value)}
              />
              {problem ? <p className="text-xs text-destructive">{problem}</p> : null}
            </div>
            <BackendFields value={backend} options={options} site={site} onChange={setBackend} />
            {usesEngine(backend.kind) ? (
              <ServingFields value={backend} installed={options.engines} onChange={setBackend} />
            ) : null}
          </fieldset>
        </CardContent>
        <SaveFooter
          busy={busy}
          disabled={!isAdmin || problem !== null || !backendValid(backend)}
          result={result}
        />
      </form>
    </Card>
  );
}

function SslCard({
  site,
  isAdmin,
  save,
  nginxPending,
  onIssued,
}: {
  site: Site;
  isAdmin: boolean;
  save: Save;
  nginxPending: boolean;
  onIssued: () => void;
}) {
  const [mode, setMode] = useState<SiteSslMode>(site.ssl.mode);
  const [email, setEmail] = useState(site.ssl.letsencryptEmail ?? "");
  const manualPath = (path: string | null) => (site.ssl.mode === "manual" ? (path ?? "") : "");
  const [certPath, setCertPath] = useState(manualPath(site.ssl.certPath));
  const [keyPath, setKeyPath] = useState(manualPath(site.ssl.keyPath));
  const [redirectHttp, setRedirectHttp] = useState(site.ssl.redirectHttp);
  const [issuing, setIssuing] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const { busy, result, send } = useSave(save);

  const ssl = {
    mode,
    certPath: mode === "manual" ? certPath.trim() : null,
    keyPath: mode === "manual" ? keyPath.trim() : null,
    redirectHttp,
    letsencryptEmail: mode === "letsencrypt" ? email.trim() || null : null,
  };

  const issue = async () => {
    setIssuing(true);
    setFailure(null);
    // prima le scelte di questa scheda, che l'emissione da sola non salverebbe
    const saved = await send({ ssl });
    if (!saved.error) {
      const started = await post("/api/sites/ssl-issue", {
        domain: site.domain,
        email: ssl.letsencryptEmail,
      });
      setFailure(started.error);
      if (started.jobId) {
        setJobId(started.jobId);
        setJobOpen(true);
      }
    }
    setIssuing(false);
  };

  const issued = site.ssl.mode === "letsencrypt" && site.certificateReady;
  const expired = (certificateDays(site) ?? 0) < 0;

  return (
    <Card>
      <form
        className="contents"
        onSubmit={(event) => {
          event.preventDefault();
          void send({ ssl });
        }}
      >
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            Certificato SSL
            <SiteSslBadge site={site} />
          </CardTitle>
          {site.certificateExpiresAt ? (
            <CardDescription>
              {expired ? "Scaduto" : "Scade"} il{" "}
              {new Date(site.certificateExpiresAt).toLocaleDateString("it-IT", {
                dateStyle: "long",
              })}
              .{" "}
              {site.ssl.mode === "selfsigned"
                ? "Nyra lo rinnova da sé un mese prima."
                : site.ssl.mode !== "letsencrypt"
                  ? "Va rinnovato a mano: quando sostituisci i file Nyra li ricarica entro un'ora."
                  : site.enabled
                    ? "Nyra lo rinnova da sé circa un mese prima."
                    : "Finché il sito è sospeso non si rinnova: succede appena lo riattivi."}
            </CardDescription>
          ) : null}
        </CardHeader>
        <CardContent>
          <fieldset disabled={!isAdmin || busy || issuing} className="flex min-w-0 flex-col gap-4">
            {site.certificateError ? (
              <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm whitespace-pre-wrap text-amber-700 dark:text-amber-400">
                Il rinnovo automatico non è riuscito, Nyra riproverà.{"\n"}
                {site.certificateError}
              </div>
            ) : null}
            <div className="flex flex-col gap-2">
              <Label htmlFor="site-ssl-mode">Certificato</Label>
              <Select value={mode} onValueChange={(value) => setMode(value as SiteSslMode)}>
                <SelectTrigger id="site-ssl-mode" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="none">Nessuno (solo HTTP)</SelectItem>
                    <SelectItem value="letsencrypt">Let&apos;s Encrypt (gratuito)</SelectItem>
                    <SelectItem value="manual">Già su questo server</SelectItem>
                    <SelectItem value="selfsigned">Autofirmato (sconsigliato)</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            {mode === "letsencrypt" ? (
              <>
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-le-email">Email (avvisi di scadenza)</Label>
                  <Input
                    id="site-le-email"
                    type="email"
                    autoComplete="off"
                    placeholder="facoltativa"
                    value={email}
                    onChange={(event) => setEmail(event.target.value)}
                  />
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="self-start"
                  disabled={!site.enabled || nginxPending}
                  onClick={() => void issue()}
                >
                  <LockIcon data-icon="inline-start" />
                  {issued ? "Rinnova certificato" : "Emetti certificato"}
                </Button>
                <p className="text-xs text-muted-foreground">
                  {nginxPending
                    ? "Il certificato si chiede dopo aver installato nginx: la verifica passa dalla porta 80."
                    : site.enabled
                    ? "Il dominio principale e tutti gli altri devono puntare a questo server ed essere raggiungibili sulla porta 80."
                    : "Riattiva il sito prima di emettere il certificato: la verifica passa dalla porta 80."}
                </p>
              </>
            ) : null}

            {mode === "manual" ? (
              <>
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-cert">Percorso certificato (fullchain)</Label>
                  <Input
                    id="site-cert"
                    autoComplete="off"
                    placeholder="/percorso/fullchain.pem"
                    value={certPath}
                    onChange={(event) => setCertPath(event.target.value)}
                  />
                </div>
                <div className="flex flex-col gap-2">
                  <Label htmlFor="site-key">Percorso chiave privata</Label>
                  <Input
                    id="site-key"
                    autoComplete="off"
                    placeholder="/percorso/privkey.pem"
                    value={keyPath}
                    onChange={(event) => setKeyPath(event.target.value)}
                  />
                </div>
              </>
            ) : null}

            {mode === "selfsigned" ? (
              <>
                <div className="flex flex-col gap-2 rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400">
                  <p className="font-medium">Sconsigliato per i siti pubblici</p>
                  <p>
                    Il certificato lo firma questo server e non un&apos;autorità riconosciuta: la
                    connessione è cifrata, ma i browser mostrano un avviso di sicurezza e alcune app e
                    API rifiutano di collegarsi. Se il sito è raggiungibile da Internet usa Let&apos;s
                    Encrypt.
                  </p>
                  <p>
                    Può servire comunque se il server è raggiungibile solo dalla rete locale (LAN),
                    dove Let&apos;s Encrypt non può verificare il dominio. In questo caso l&apos;avviso si
                    può togliere: basta installare questo server come autorità di certificazione (CA)
                    sui dispositivi da cui apri il sito.
                  </p>
                </div>
                <SiteCaGuide domain={site.domain} />
              </>
            ) : null}

            {mode !== "none" ? (
              <Label className="font-normal">
                <Checkbox
                  checked={redirectHttp}
                  onCheckedChange={(value) => setRedirectHttp(value === true)}
                />
                Reindirizza HTTP su HTTPS (quando il certificato è attivo)
              </Label>
            ) : null}
            {failure ? (
              <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
                {failure}
              </p>
            ) : null}
          </fieldset>
        </CardContent>
        <SaveFooter
          busy={busy}
          disabled={
            !isAdmin || issuing || (mode === "manual" && (ssl.certPath === "" || ssl.keyPath === ""))
          }
          result={result}
        />
        <JobLogDialog
          open={jobOpen}
          onOpenChange={setJobOpen}
          jobId={jobId}
          title={`Certificato Let's Encrypt — ${site.domain}`}
          pollPath="/api/sites/job"
          onSettled={onIssued}
        />
      </form>
    </Card>
  );
}

function SitePage({
  site,
  sites,
  options,
  nginxPending,
}: {
  site: Site;
  sites: Site[];
  options: SiteOptions;
  nginxPending: boolean;
}) {
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";
  const { revalidate } = useRevalidator();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const [deleting, setDeleting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);

  // una shell può tutto sul sito: solo per gli admin, come il terminale del server
  const hasTerminal = isAdmin && site.kind !== "proxy";
  const laravel = useLaravel(site, searchParams.get("tab") === "laravel");
  const hasWordPress = site.kind === "php" && !laravel.found;
  const tabs = ["general", "stats", ...(site.kind === "node" ? ["app"] : []), ...(site.kind === "php" ? ["php", "composer"] : []), ...(laravel.found ? ["laravel"] : hasWordPress ? ["wordpress"] : []), "cache", ...(site.kind === "proxy" ? [] : ["cron"]), "git", "database", "ssl", "waf", "backup", "config", "sftp", "ssh", ...(hasTerminal ? ["terminal"] : []), "logs"];
  const wanted = searchParams.get("tab") ?? "";
  const tab = tabs.includes(wanted) ? wanted : "general";
  const filesUrl = siteFilesUrl(site);
  // la shell parte alla prima visita e poi resta aperta cambiando scheda
  const [terminalOpened, setTerminalOpened] = useState(false);
  if (tab === "terminal" && !terminalOpened) setTerminalOpened(true);

  const save: Save = async (change) => {
    const saved = await saveSite("update", { ...siteSettings(site), ...change });
    if (!saved.error) await revalidate();
    return saved;
  };

  const run = async (action: string, payload: object) => {
    setBusy(true);
    const next = await post(`/api/sites/${action}`, { domain: site.domain, ...payload });
    setResult(next);
    await revalidate();
    setBusy(false);
  };

  return (
    <div className="flex flex-1 flex-col gap-4">
      <BackLink />
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-lg font-semibold break-all">{site.domain}</h1>
        <Badge variant="outline">{kindLabel(site)}</Badge>
        {site.appState && site.appState !== "active" ? (
          <Badge variant="destructive">
            {site.appState === "failed" ? "app in errore" : "app ferma"}
          </Badge>
        ) : null}
        <SiteSwitch
          site={site}
          disabled={!canOperate || busy}
          onChange={(enabled) => void run("toggle", { enabled })}
        />
        <div className="ml-auto flex flex-wrap gap-2">
          <Button variant="outline" size="sm" asChild>
            <a href={siteUrl(site)} target="_blank" rel="noreferrer">
              <ExternalLinkIcon data-icon="inline-start" />
              Apri il sito
            </a>
          </Button>
          {filesUrl ? (
            <Button variant="outline" size="sm" asChild>
              <Link to={filesUrl}>
                <FolderIcon data-icon="inline-start" />
                File
              </Link>
            </Button>
          ) : null}
          {restartable(site) && tab !== "app" ? (
            <Button
              variant="outline"
              size="sm"
              disabled={!canOperate || busy || !site.enabled}
              onClick={() => void run("restart", {})}
            >
              <RotateCwIcon data-icon="inline-start" />
              Riavvia app
            </Button>
          ) : null}
          <Button
            variant="outline"
            size="sm"
            className="text-destructive"
            disabled={!isAdmin || busy}
            onClick={() => setDeleting(true)}
          >
            <Trash2Icon data-icon="inline-start" />
            Elimina
          </Button>
        </div>
      </div>

      {nginxPending ? <NginxPending /> : null}

      {site.enabled ? null : (
        <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400">
          Il sito è sospeso: i visitatori vedono la pagina &quot;Sito sospeso&quot;. Riattivalo
          dall&apos;interruttore accanto al nome.
        </div>
      )}

      {result?.error ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm whitespace-pre-wrap text-destructive"
        >
          {result.error}
        </div>
      ) : result?.warning ? (
        <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm whitespace-pre-wrap text-amber-700 dark:text-amber-400">
          {result.warning}
        </div>
      ) : null}

      <Tabs
        value={tab}
        onValueChange={(value) => setSearchParams({ tab: value }, { replace: true })}
        className="flex min-w-0 flex-col gap-4 *:data-[slot=tabs-content]:max-w-4xl"
      >
        <ScrollTabsList active={tab}>
          <TabsTrigger value="general">
            <SettingsIcon />
            Generale
          </TabsTrigger>
          <TabsTrigger value="stats">
            <ChartLineIcon />
            Statistiche
          </TabsTrigger>
          {site.kind === "node" ? (
            <TabsTrigger value="app">
              <HexagonIcon />
              App
            </TabsTrigger>
          ) : null}
          {site.kind === "php" ? (
            <TabsTrigger value="php">
              <GaugeIcon />
              PHP
            </TabsTrigger>
          ) : null}
          {site.kind === "php" ? (
            <TabsTrigger value="composer">
              <PackageIcon />
              Composer
            </TabsTrigger>
          ) : null}
          {laravel.found ? (
            <TabsTrigger value="laravel">
              <LayersIcon />
              Laravel
            </TabsTrigger>
          ) : hasWordPress ? (
            <TabsTrigger value="wordpress">
              <NewspaperIcon />
              WordPress
            </TabsTrigger>
          ) : null}
          <TabsTrigger value="cache">
            <ZapIcon />
            Cache
          </TabsTrigger>
          {site.kind === "proxy" ? null : (
            <TabsTrigger value="cron">
              <ClockIcon />
              Cron
            </TabsTrigger>
          )}
          <TabsTrigger value="git">
            <GitBranchIcon />
            Git
          </TabsTrigger>
          <TabsTrigger value="database">
            <DatabaseIcon />
            Database
          </TabsTrigger>
          <TabsTrigger value="ssl">
            <LockIcon />
            SSL
          </TabsTrigger>
          <TabsTrigger value="waf">
            <ShieldIcon />
            WAF
          </TabsTrigger>
          <TabsTrigger value="backup">
            <ArchiveIcon />
            Backup
          </TabsTrigger>
          <TabsTrigger value="config">
            <FileCodeIcon />
            Configurazione
          </TabsTrigger>
          <TabsTrigger value="sftp">
            <FolderUpIcon />
            SFTP
          </TabsTrigger>
          <TabsTrigger value="ssh">
            <TerminalIcon />
            SSH
          </TabsTrigger>
          {hasTerminal ? (
            <TabsTrigger value="terminal">
              <SquareTerminalIcon />
              Terminale
            </TabsTrigger>
          ) : null}
          <TabsTrigger value="logs">
            <ScrollTextIcon />
            Log
          </TabsTrigger>
        </ScrollTabsList>
        {/* forceMount: cambiando scheda non si perde ciò che non è ancora salvato */}
        <TabsContent value="general" forceMount className="data-[state=inactive]:hidden">
          {/* il comando di avvio può cambiare anche dalla scheda App */}
          <GeneralCard key={site.startCommand} site={site} options={options} isAdmin={isAdmin} save={save} />
        </TabsContent>
        {site.kind === "node" ? (
          <TabsContent value="app" forceMount className="data-[state=inactive]:hidden">
            <SiteApp site={site} isAdmin={isAdmin} canOperate={canOperate} active={tab === "app"} onChanged={revalidate} />
          </TabsContent>
        ) : null}
        {site.kind === "php" ? (
          <TabsContent value="php" forceMount className="data-[state=inactive]:hidden">
            <SitePhp site={site} isAdmin={isAdmin} />
          </TabsContent>
        ) : null}
        {site.kind === "php" ? (
          <TabsContent value="composer">
            <SiteComposer site={site} isAdmin={isAdmin} />
          </TabsContent>
        ) : null}
        {laravel.found && laravel.data ? (
          <TabsContent value="laravel" forceMount className="data-[state=inactive]:hidden">
            <SiteLaravel
              site={site}
              data={laravel.data}
              reload={laravel.reload}
              isAdmin={isAdmin}
              canOperate={canOperate}
              usePublicDir={(publicDir) => save({ publicDir })}
            />
          </TabsContent>
        ) : null}
        {hasWordPress ? (
          <TabsContent value="wordpress">
            <SiteWordPress
              key={site.domain}
              site={site}
              isAdmin={isAdmin}
              canOperate={canOperate}
              onChanged={() => void revalidate()}
            />
          </TabsContent>
        ) : null}
        <TabsContent value="cache">
          <SiteCache
            key={site.engine + site.kind}
            site={site}
            isAdmin={isAdmin}
            canOperate={canOperate}
          />
        </TabsContent>
        <TabsContent value="stats" className="max-w-none!">
          <SiteStats site={site} />
        </TabsContent>
        {site.kind === "proxy" ? null : (
          <TabsContent value="cron">
            <SiteCron site={site} isAdmin={isAdmin} canOperate={canOperate} />
          </TabsContent>
        )}
        <TabsContent value="git">
          <SiteGitTab site={site} isAdmin={isAdmin} canOperate={canOperate} />
        </TabsContent>
        <TabsContent value="database">
          <SiteDatabases
            site={site}
            isAdmin={isAdmin}
            canOperate={canOperate}
            onChange={() => void revalidate()}
          />
        </TabsContent>
        <TabsContent value="ssl" forceMount className="data-[state=inactive]:hidden">
          <SslCard
            site={site}
            isAdmin={isAdmin}
            save={save}
            nginxPending={nginxPending}
            onIssued={() => void revalidate()}
          />
        </TabsContent>
        <TabsContent value="waf">
          <SiteWaf site={site} isAdmin={isAdmin} />
        </TabsContent>
        <TabsContent value="backup">
          <SiteBackups site={site} isAdmin={isAdmin} canOperate={canOperate} />
        </TabsContent>
        <TabsContent value="config">
          <SiteConfig site={site} isAdmin={isAdmin} />
        </TabsContent>
        <TabsContent value="sftp">
          <SiteSftp site={site} isAdmin={isAdmin} />
        </TabsContent>
        <TabsContent value="ssh">
          <SiteSsh site={site} isAdmin={isAdmin} />
        </TabsContent>
        {hasTerminal && terminalOpened ? (
          <TabsContent value="terminal" forceMount className="max-w-none! data-[state=inactive]:hidden">
            <div className="flex h-[calc(100svh-15rem)] min-h-96 flex-col">
              <WebTerminal domain={site.domain} />
            </div>
          </TabsContent>
        ) : null}
        <TabsContent value="logs">
          <SiteLogs site={site} />
        </TabsContent>
      </Tabs>

      {deleting ? (
        <SiteDeleteDialog
          site={site}
          sites={sites}
          onClose={(changed) => {
            setDeleting(false);
            if (changed) void revalidate();
          }}
          onDeleted={() => void navigate("/webserver")}
        />
      ) : null}
    </div>
  );
}

export default function WebserverSite({ loaderData, params }: Route.ComponentProps) {
  const { site, sites, options, nginxPending, error } = loaderData;
  if (site) return <SitePage key={site.domain} site={site} sites={sites} options={options} nginxPending={nginxPending} />;
  return (
    <div className="flex flex-1 flex-col gap-4">
      <BackLink />
      {error ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive"
        >
          {error}
        </div>
      ) : (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <GlobeIcon />
            </EmptyMedia>
            <EmptyTitle>Sito non trovato</EmptyTitle>
            <EmptyDescription>{params.domain} non esiste o è stato eliminato.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}
    </div>
  );
}
