import { useState } from "react";
import { Link, useRevalidator, useRouteLoaderData } from "react-router";
import {
  ChevronDownIcon,
  ExternalLinkIcon,
  FolderIcon,
  GlobeIcon,
  MoreHorizontalIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCwIcon,
  ScrollTextIcon,
  SettingsIcon,
  TerminalIcon,
  Trash2Icon,
} from "lucide-react";
import { NginxPending } from "~/components/nginx-pending";
import { SiteCreateDialog } from "~/components/site-create-dialog";
import { SiteDeleteDialog } from "~/components/site-delete-dialog";
import { SiteUsage, type SitesUsage } from "~/components/site-usage";
import { SiteSslBadge } from "~/components/site-ssl-badge";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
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
import { Switch } from "~/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import {
  ENGINES,
  kindLabel,
  loadSites,
  post,
  siteFilesUrl,
  sitePageUrl,
  restartable,
  siteSettings,
  siteUrl,
  phpChoices,
  saveSite,
  type PostResult,
  type Site,
} from "~/lib/sites";
import { usePolled } from "~/lib/use-polled";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/webserver";

export const clientLoader = loadSites;

/** Il tipo di sito; per PHP è anche il menu per cambiare versione. */
function KindCell({
  site,
  choices,
  disabled,
  onPhpChange,
}: {
  site: Site;
  choices: string[];
  disabled: boolean;
  onPhpChange: (version: string) => void;
}) {
  const others = choices.filter((version) => version !== site.phpVersion);
  return (
    <div className="flex flex-wrap items-center gap-1">
      {site.kind === "php" && others.length > 0 ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild disabled={disabled}>
            <Button
              variant="outline"
              size="sm"
              className="h-6 px-2 text-xs"
              aria-label={`${kindLabel(site)}: cambia versione per ${site.domain}`}
            >
              {kindLabel(site)}
              <ChevronDownIcon data-icon="inline-end" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-auto">
            {others.map((version) => (
              <DropdownMenuItem key={version} onSelect={() => onPhpChange(version)}>
                Passa a PHP {version}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <Badge variant="outline">{kindLabel(site)}</Badge>
      )}
      {site.engine !== "nginx" ? (
        <Badge variant="secondary">
          {ENGINES.find((item) => item.value === site.engine)?.label}
        </Badge>
      ) : null}
    </div>
  );
}

export default function Webserver({ loaderData }: Route.ComponentProps) {
  const { sites, supported, message, nginxPending, phpVersions, lsphpVersions, frankenphpVersions, nodeVersions, engines, error } = loaderData;
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";
  const revalidator = useRevalidator();
  // l'agent legge i processi ogni 15 secondi
  const usage = usePolled<SitesUsage>("/api/sites/stats/usage", 15_000).state?.data;

  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<Site | null>(null);
  const [filter, setFilter] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  // l'operazione è riuscita, ma ad esempio nginx è fermo
  const [warning, setWarning] = useState<string | null>(null);

  const options = { phpVersions, lsphpVersions, frankenphpVersions, nodeVersions, engines };

  const finish = async (request: Promise<PostResult>) => {
    setBusy(true);
    const result = await request;
    setFailure(result.error);
    setWarning(result.warning);
    await revalidator.revalidate();
    setBusy(false);
  };
  const run = (action: string, payload: object) => finish(post(`/api/sites/${action}`, payload));

  const wanted = filter.trim().toLowerCase();
  const visible = sites.filter((site) =>
    [site.domain, ...site.aliases, ...site.databases.map((item) => item.name)].some((text) =>
      text.toLowerCase().includes(wanted),
    ),
  );
  const bannerError = error ?? failure;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-lg font-semibold">Siti web</h1>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {sites.length > 0 ? (
            <Input
              type="search"
              className="h-8 w-52"
              placeholder="Cerca dominio o database"
              aria-label="Cerca dominio o database"
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
            />
          ) : null}
          <Button size="sm" disabled={!isAdmin || !supported} onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Nuovo sito
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={() => void revalidator.revalidate()}
            disabled={revalidator.state !== "idle"}
          >
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </div>
      </div>

      {bannerError ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm whitespace-pre-wrap text-destructive"
        >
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

      {nginxPending ? <NginxPending /> : null}

      {sites.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <GlobeIcon />
            </EmptyMedia>
            <EmptyTitle>Nessun sito configurato</EmptyTitle>
            <EmptyDescription>
              Crea un sito PHP, statico, Node.js oppure un reverse proxy verso un&apos;app locale. I
              database e il certificato si possono creare insieme al sito.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : visible.length === 0 ? (
        <p className="text-sm text-muted-foreground">Nessun sito corrisponde alla ricerca.</p>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Dominio</TableHead>
                <TableHead>Attivo</TableHead>
                <TableHead>Utilizzo</TableHead>
                <TableHead>Tipo</TableHead>
                <TableHead>Database</TableHead>
                <TableHead>SSL</TableHead>
                <TableHead className="text-right">Azioni</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.map((site) => {
                const filesUrl = siteFilesUrl(site);
                return (
                  <TableRow key={site.domain}>
                    <TableCell>
                      <div className="flex items-center gap-1">
                        <Link
                          to={sitePageUrl(site.domain)}
                          className="font-medium underline-offset-4 hover:underline"
                        >
                          {site.domain}
                        </Link>
                        <Button variant="ghost" size="icon" className="size-6" asChild>
                          <a
                            href={siteUrl(site)}
                            target="_blank"
                            rel="noreferrer"
                            aria-label={`Apri ${site.domain} in una nuova scheda`}
                          >
                            <ExternalLinkIcon className="size-3.5" />
                          </a>
                        </Button>
                      </div>
                      {site.aliases.length > 0 ? (
                        <div className="text-xs text-muted-foreground">
                          {site.aliases.join(", ")}
                        </div>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2">
                        <Switch
                          checked={site.enabled}
                          disabled={!canOperate || busy}
                          aria-label={`${site.domain} attivo`}
                          onCheckedChange={(enabled) =>
                            void run("toggle", { domain: site.domain, enabled })
                          }
                        />
                        {site.appState && site.appState !== "active" ? (
                          <Badge variant="destructive">
                            {site.appState === "failed" ? "app in errore" : "app ferma"}
                          </Badge>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell>
                      <SiteUsage site={site} usage={usage} />
                    </TableCell>
                    <TableCell>
                      <KindCell
                        site={site}
                        choices={phpChoices(site.engine, options)}
                        disabled={!isAdmin || busy}
                        onPhpChange={(phpVersion) =>
                          void finish(saveSite("update", { ...siteSettings(site), phpVersion }))
                        }
                      />
                    </TableCell>
                    <TableCell>
                      <Link
                        to={sitePageUrl(site.domain, "database")}
                        className="text-sm underline-offset-4 hover:underline"
                      >
                        {site.databases.length > 0 ? (
                          site.databases.map((item) => item.name).join(", ")
                        ) : (
                          <span className="text-muted-foreground">
                            {isAdmin ? "+ Aggiungi" : "nessuno"}
                          </span>
                        )}
                      </Link>
                    </TableCell>
                    <TableCell>
                      <Link
                        to={sitePageUrl(site.domain, "ssl")}
                        aria-label={`Certificato di ${site.domain}`}
                      >
                        <SiteSslBadge site={site} />
                      </Link>
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-1">
                        {filesUrl ? (
                          <Button variant="outline" size="sm" asChild>
                            <Link to={filesUrl} title={site.root}>
                              <FolderIcon data-icon="inline-start" />
                              File
                            </Link>
                          </Button>
                        ) : null}
                        <Button variant="outline" size="sm" asChild>
                          <Link to={sitePageUrl(site.domain)}>
                            <SettingsIcon data-icon="inline-start" />
                            Gestisci
                          </Link>
                        </Button>
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button variant="ghost" size="icon" className="size-8">
                              <MoreHorizontalIcon />
                              <span className="sr-only">Altre azioni per {site.domain}</span>
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="w-auto">
                            {restartable(site) ? (
                              <>
                                <DropdownMenuItem
                                  disabled={!canOperate || busy || !site.enabled}
                                  onSelect={() => void run("restart", { domain: site.domain })}
                                >
                                  <RotateCwIcon />
                                  Riavvia app
                                </DropdownMenuItem>
                                <DropdownMenuSeparator />
                              </>
                            ) : null}
                            <DropdownMenuItem asChild>
                              <Link to={sitePageUrl(site.domain, "logs")}>
                                <ScrollTextIcon />
                                Log
                              </Link>
                            </DropdownMenuItem>
                            <DropdownMenuItem asChild>
                              <Link to={sitePageUrl(site.domain, "ssh")}>
                                <TerminalIcon />
                                Accesso SSH
                              </Link>
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem
                              variant="destructive"
                              disabled={!isAdmin || busy}
                              onSelect={() => setDeleting(site)}
                            >
                              <Trash2Icon />
                              Elimina
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}

      {creating ? (
        <SiteCreateDialog
          sites={sites}
          options={options}
          nginxPending={nginxPending}
          onClose={() => setCreating(false)}
          onCreated={() => void revalidator.revalidate()}
        />
      ) : null}
      {deleting ? (
        <SiteDeleteDialog
          site={deleting}
          sites={sites}
          onClose={(changed) => {
            setDeleting(null);
            if (changed) void revalidator.revalidate();
          }}
          onDeleted={(next) => {
            setDeleting(null);
            setFailure(null);
            setWarning(next);
            void revalidator.revalidate();
          }}
        />
      ) : null}
    </div>
  );
}
