import { useEffect, useState } from "react";
import { useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import {
  ContainerIcon,
  FileTextIcon,
  MoreHorizontalIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SquareIcon,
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { apiFetch } from "~/lib/api";
import type { loader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/docker.containers";

type DockerContainer = {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  ports: string;
  createdAt: string;
};

export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/docker/containers");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      containers: [] as DockerContainer[],
      error: body?.error ?? `impossibile leggere i container (HTTP ${response.status})`,
    };
  }
  const { containers } = (await response.json()) as { containers: DockerContainer[] };
  return { containers, error: null };
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const id = String(formData.get("id") ?? "");
  const containerAction = String(formData.get("action") ?? "");
  const response = await apiFetch(request, "/api/docker/containers/action", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ id, action: containerAction }),
  });
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return { error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
  }
  return { ok: true as const, error: null };
}

function StateBadge({ state }: { state: string }) {
  if (state === "running") {
    return (
      <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
        running
      </Badge>
    );
  }
  if (state === "paused") {
    return <Badge variant="secondary">paused</Badge>;
  }
  if (state === "dead" || state === "restarting") {
    return <Badge variant="destructive">{state}</Badge>;
  }
  return <Badge variant="outline">{state || "sconosciuto"}</Badge>;
}

export default function DockerContainers({ loaderData }: Route.ComponentProps) {
  const { containers, error } = loaderData;

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canOperate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";

  const actionFetcher = useFetcher<typeof action>();
  const revalidator = useRevalidator();

  const [removeTarget, setRemoveTarget] = useState<DockerContainer | null>(null);
  const [logsTarget, setLogsTarget] = useState<DockerContainer | null>(null);
  const [logs, setLogs] = useState<string | null>(null);

  const busy = actionFetcher.state !== "idle";
  const busyId = busy ? String(actionFetcher.formData?.get("id") ?? "") : null;

  const runAction = (id: string, containerAction: string) => {
    actionFetcher.submit({ id, action: containerAction }, { method: "post" });
  };

  useEffect(() => {
    if (!logsTarget) {
      setLogs(null);
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const response = await fetch(
          `/docker/logs?id=${encodeURIComponent(logsTarget.id)}&tail=500`,
        );
        const body = (await response.json()) as { logs?: string; error?: string };
        if (!cancelled) {
          setLogs(response.ok ? (body.logs ?? "") : `errore: ${body.error ?? response.status}`);
        }
      } catch {
        if (!cancelled) setLogs("errore di rete durante la lettura dei log");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [logsTarget]);

  const bannerError = error ?? actionFetcher.data?.error ?? null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">Container</h1>
        <Button
          variant="outline"
          size="sm"
          className="ml-auto"
          onClick={() => revalidator.revalidate()}
          disabled={revalidator.state !== "idle"}
        >
          <RefreshCwIcon data-icon="inline-start" />
          Aggiorna
        </Button>
      </div>

      {bannerError ? (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {bannerError}
        </div>
      ) : null}

      {containers.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ContainerIcon />
            </EmptyMedia>
            <EmptyTitle>Nessun container</EmptyTitle>
            <EmptyDescription>
              {error
                ? "Docker non è raggiungibile: controlla che sia installato e in esecuzione."
                : "Non ci sono container. Scarica un'immagine dall'Hub o crea un progetto Compose."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Nome</TableHead>
                <TableHead className="hidden md:table-cell">Immagine</TableHead>
                <TableHead>Stato</TableHead>
                <TableHead className="hidden lg:table-cell">Porte</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {containers.map((container) => (
                <TableRow key={container.id}>
                  <TableCell>
                    <div className="font-medium">{container.name}</div>
                    <div className="font-mono text-xs text-muted-foreground">
                      {container.id}
                    </div>
                  </TableCell>
                  <TableCell className="hidden max-w-64 truncate md:table-cell">
                    {container.image}
                  </TableCell>
                  <TableCell>
                    <StateBadge state={container.state} />
                    <div className="mt-1 hidden text-xs text-muted-foreground sm:block">
                      {container.status}
                    </div>
                  </TableCell>
                  <TableCell className="hidden max-w-56 truncate font-mono text-xs lg:table-cell">
                    {container.ports || "—"}
                  </TableCell>
                  <TableCell>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button
                          variant="ghost"
                          size="icon"
                          className="size-8"
                          disabled={busyId === container.id}
                        >
                          <MoreHorizontalIcon />
                          <span className="sr-only">Azioni per {container.name}</span>
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        {container.state === "running" ? (
                          <>
                            <DropdownMenuItem
                              disabled={!canOperate || busy}
                              onSelect={() => runAction(container.id, "stop")}
                            >
                              <SquareIcon />
                              Ferma
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              disabled={!canOperate || busy}
                              onSelect={() => runAction(container.id, "restart")}
                            >
                              <RotateCcwIcon />
                              Riavvia
                            </DropdownMenuItem>
                          </>
                        ) : (
                          <DropdownMenuItem
                            disabled={!canOperate || busy}
                            onSelect={() => runAction(container.id, "start")}
                          >
                            <PlayIcon />
                            Avvia
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuItem onSelect={() => setLogsTarget(container)}>
                          <FileTextIcon />
                          Log
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          disabled={!isAdmin || busy}
                          onSelect={() => setRemoveTarget(container)}
                        >
                          <Trash2Icon />
                          Rimuovi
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
        open={logsTarget !== null}
        onOpenChange={(open) => {
          if (!open) setLogsTarget(null);
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>Log — {logsTarget?.name}</DialogTitle>
            <DialogDescription>Ultime 500 righe.</DialogDescription>
          </DialogHeader>
          <pre className="max-h-96 min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap">
            {logs ?? "Caricamento…"}
          </pre>
          <DialogFooter>
            <Button variant="outline" onClick={() => setLogsTarget(null)}>
              Chiudi
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={removeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRemoveTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Rimuovere {removeTarget?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Il container verrà fermato e rimosso. I volumi associati non vengono toccati.
              L'operazione non può essere annullata.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removeTarget) {
                  runAction(removeTarget.id, "remove");
                  setRemoveTarget(null);
                }
              }}
            >
              Rimuovi
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
