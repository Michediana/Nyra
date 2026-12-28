import { useEffect, useRef, useState } from "react";
import { useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import {
  ArrowDownIcon,
  ArrowUpIcon,
  DownloadIcon,
  LayersIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { Textarea } from "~/components/ui/textarea";
import { JobLogDialog } from "~/components/job-log-dialog";
import { apiFetch } from "~/lib/api";
import { exposedPorts } from "~/lib/compose-ports";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/docker.compose";

type ComposeProject = {
  name: string;
  status: string;
};

const COMPOSE_TEMPLATE = `services:
  app:
    image: nginx:alpine
    ports:
      - "127.0.0.1:8080:80"
    restart: unless-stopped
`;

export async function clientLoader() {
  const response = await apiFetch("/api/docker/compose");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      projects: [] as ComposeProject[],
      error: body?.error ?? `impossibile leggere i progetti (HTTP ${response.status})`,
    };
  }
  const { projects } = (await response.json()) as { projects: ComposeProject[] };
  return { projects, error: null };
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");
  const name = String(formData.get("name") ?? "").trim();
  if (!name) return { error: "il nome del progetto è obbligatorio" };

  switch (intent) {
    case "write": {
      const content = String(formData.get("content") ?? "");
      if (!content.trim()) return { error: "il file compose non può essere vuoto" };
      const response = await apiFetch("/api/docker/compose/file", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ name, content }),
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        return { error: body?.error ?? `salvataggio fallito (HTTP ${response.status})` };
      }
      return { ok: true as const, saved: name, error: null };
    }
    case "delete": {
      const response = await apiFetch("/api/docker/compose/delete", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ name }),
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        return { error: body?.error ?? `eliminazione fallita (HTTP ${response.status})` };
      }
      return { ok: true as const, error: null };
    }
    case "compose-action": {
      const composeAction = String(formData.get("action") ?? "");
      const response = await apiFetch("/api/docker/compose/action", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ name, action: composeAction }),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok || !body?.jobId) {
        return { error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
      }
      return {
        ok: true as const,
        jobId: body.jobId,
        jobTitle: `compose ${composeAction} — ${name}`,
        error: null,
      };
    }
    default:
      return { error: "azione sconosciuta" };
  }
}

export default function DockerCompose({ loaderData }: Route.ComponentProps) {
  const { projects, error } = loaderData;

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";

  const writeFetcher = useFetcher<typeof clientAction>();
  const deleteFetcher = useFetcher<typeof clientAction>();
  const composeActionFetcher = useFetcher<typeof clientAction>();
  const revalidator = useRevalidator();

  // editor: null = chiuso, "" = nuovo progetto, altrimenti progetto esistente
  const [editorProject, setEditorProject] = useState<string | null>(null);
  const [editorContent, setEditorContent] = useState("");
  const [editorLoading, setEditorLoading] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<ComposeProject | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobTitle, setJobTitle] = useState("");
  const [jobDialogOpen, setJobDialogOpen] = useState(false);
  const seenJobIdRef = useRef<string | null>(null);

  const isNewProject = editorProject === "";
  const exposed = editorProject !== null && !editorLoading ? exposedPorts(editorContent) : [];

  const openEditor = async (name: string | "") => {
    setEditorProject(name);
    if (name === "") {
      setEditorContent(COMPOSE_TEMPLATE);
      return;
    }
    setEditorLoading(true);
    setEditorContent("");
    try {
      const response = await fetch(`/api/docker/compose/file?name=${encodeURIComponent(name)}`);
      const body = (await response.json()) as { content?: string; error?: string };
      setEditorContent(
        response.ok ? (body.content ?? "") : `# errore: ${body.error ?? response.status}`,
      );
    } catch {
      setEditorContent("# errore di rete durante la lettura del file");
    } finally {
      setEditorLoading(false);
    }
  };

  useEffect(() => {
    if (writeFetcher.state === "idle" && writeFetcher.data?.ok) {
      setEditorProject(null);
      revalidator.revalidate();
    }
    // revalidator è stabile tra i render
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [writeFetcher.state, writeFetcher.data]);

  useEffect(() => {
    const data = composeActionFetcher.data;
    const newJobId = data && "jobId" in data ? data.jobId : null;
    if (
      composeActionFetcher.state === "idle" &&
      newJobId &&
      newJobId !== seenJobIdRef.current
    ) {
      seenJobIdRef.current = newJobId;
      setJobId(newJobId);
      setJobTitle(data && "jobTitle" in data ? (data.jobTitle ?? "") : "");
      setJobDialogOpen(true);
    }
  }, [composeActionFetcher.state, composeActionFetcher.data]);

  const runComposeAction = (name: string, composeAction: string) => {
    composeActionFetcher.submit(
      { intent: "compose-action", name, action: composeAction },
      { method: "post" },
    );
  };

  const busy = composeActionFetcher.state !== "idle";

  const bannerError =
    error ??
    deleteFetcher.data?.error ??
    composeActionFetcher.data?.error ??
    null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">Compose</h1>
        <div className="ml-auto flex items-center gap-2">
          <Button size="sm" disabled={!isAdmin} onClick={() => void openEditor("")}>
            <PlusIcon data-icon="inline-start" />
            Nuovo progetto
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
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {bannerError}
        </div>
      ) : null}

      {projects.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <LayersIcon />
            </EmptyMedia>
            <EmptyTitle>Nessun progetto compose</EmptyTitle>
            <EmptyDescription>
              Crea un progetto per definire uno stack di container con docker compose.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Progetto</TableHead>
                <TableHead>Stato</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {projects.map((project) => {
                const running = project.status.includes("running");
                return (
                  <TableRow key={project.name}>
                    <TableCell className="font-medium">{project.name}</TableCell>
                    <TableCell>
                      {running ? (
                        <Badge
                          variant="secondary"
                          className="text-emerald-600 dark:text-emerald-400"
                        >
                          {project.status}
                        </Badge>
                      ) : (
                        <Badge variant="outline">{project.status}</Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon" className="size-8">
                            <MoreHorizontalIcon />
                            <span className="sr-only">Azioni per {project.name}</span>
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem
                            disabled={!canOperate || busy}
                            onSelect={() => runComposeAction(project.name, "up")}
                          >
                            <ArrowUpIcon />
                            Up
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            disabled={!canOperate || busy}
                            onSelect={() => runComposeAction(project.name, "down")}
                          >
                            <ArrowDownIcon />
                            Down
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            disabled={!canOperate || busy}
                            onSelect={() => runComposeAction(project.name, "restart")}
                          >
                            <RotateCcwIcon />
                            Restart
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            disabled={!canOperate || busy}
                            onSelect={() => runComposeAction(project.name, "pull")}
                          >
                            <DownloadIcon />
                            Pull immagini
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem
                            disabled={!isAdmin}
                            onSelect={() => void openEditor(project.name)}
                          >
                            <PencilIcon />
                            Modifica file
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            variant="destructive"
                            disabled={!isAdmin || deleteFetcher.state !== "idle"}
                            onSelect={() => setDeleteTarget(project)}
                          >
                            <Trash2Icon />
                            Elimina
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog
        open={editorProject !== null}
        onOpenChange={(open) => {
          if (!open) setEditorProject(null);
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <writeFetcher.Form method="post" className="contents">
            <DialogHeader>
              <DialogTitle>
                {isNewProject ? "Nuovo progetto compose" : `Modifica — ${editorProject}`}
              </DialogTitle>
              <DialogDescription>
                Il file docker-compose.yml del progetto, gestito dal pannello.
              </DialogDescription>
            </DialogHeader>
            <input type="hidden" name="intent" value="write" />
            {isNewProject ? (
              <div className="flex flex-col gap-2">
                <Label htmlFor="compose-name">Nome progetto</Label>
                <Input
                  id="compose-name"
                  name="name"
                  autoComplete="off"
                  placeholder="es. wordpress (minuscole, numeri, - e _)"
                  pattern="[a-z0-9][a-z0-9_\-]*"
                  required
                />
              </div>
            ) : (
              <input type="hidden" name="name" value={editorProject ?? ""} />
            )}
            <Textarea
              name="content"
              value={editorLoading ? "Caricamento…" : editorContent}
              onChange={(event) => setEditorContent(event.target.value)}
              disabled={editorLoading}
              spellCheck={false}
              className="max-h-96 min-h-64 font-mono text-xs"
            />
            {exposed.length > 0 ? (
              <div role="status" className="rounded-lg bg-amber-500/10 px-3 py-2 text-sm">
                <p className="font-medium text-amber-700 dark:text-amber-400">
                  {exposed.length === 1
                    ? `La porta ${exposed[0]} è pubblicata su tutti gli indirizzi del server`
                    : `Le porte ${exposed.join(", ")} sono pubblicate su tutti gli indirizzi del server`}
                </p>
                <p className="text-muted-foreground">
                  Se serve solo a un sito su questo server, scrivi{" "}
                  <code>127.0.0.1:{exposed[0]}:…</code> e usa un reverse proxy. Se deve essere
                  raggiungibile da fuori, controlla la pagina Firewall.
                </p>
              </div>
            ) : null}
            {writeFetcher.data?.error ? (
              <p className="text-sm text-destructive">{writeFetcher.data.error}</p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditorProject(null)}>
                Annulla
              </Button>
              <Button
                type="submit"
                disabled={!isAdmin || editorLoading || writeFetcher.state !== "idle"}
              >
                {writeFetcher.state !== "idle" ? "Salvataggio…" : "Salva"}
              </Button>
            </DialogFooter>
          </writeFetcher.Form>
        </DialogContent>
      </Dialog>

      <JobLogDialog
        open={jobDialogOpen}
        onOpenChange={setJobDialogOpen}
        jobId={jobId}
        title={jobTitle}
        pollPath="/api/docker/job"
        onSettled={() => revalidator.revalidate()}
      />

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare {deleteTarget?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Il file compose verrà eliminato dal pannello. Se lo stack è in esecuzione
              l'eliminazione viene rifiutata: esegui prima "Down".
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleteTarget) {
                  deleteFetcher.submit(
                    { intent: "delete", name: deleteTarget.name },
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
