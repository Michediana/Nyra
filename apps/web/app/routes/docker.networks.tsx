import { useEffect, useState } from "react";
import { useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import { NetworkIcon, PlusIcon, RefreshCwIcon, Trash2Icon } from "lucide-react";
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
import { apiFetch } from "~/lib/api";
import type { loader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/docker.networks";

type DockerNetwork = {
  id: string;
  name: string;
  driver: string;
  scope: string;
  builtin: boolean;
};

export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/docker/networks");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      networks: [] as DockerNetwork[],
      error: body?.error ?? `impossibile leggere le reti (HTTP ${response.status})`,
    };
  }
  const { networks } = (await response.json()) as { networks: DockerNetwork[] };
  return { networks, error: null };
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");
  const name = String(formData.get("name") ?? "").trim();
  if (!name) return { error: "il nome della rete è obbligatorio" };

  const endpoint =
    intent === "create" ? "/api/docker/networks/create" : "/api/docker/networks/remove";
  const response = await apiFetch(request, endpoint, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ name }),
  });
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return { error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
  }
  return { ok: true as const, error: null };
}

export default function DockerNetworks({ loaderData }: Route.ComponentProps) {
  const { networks, error } = loaderData;

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canCreate = role === "admin" || role === "operator";
  const isAdmin = role === "admin";

  const createFetcher = useFetcher<typeof action>();
  const removeFetcher = useFetcher<typeof action>();
  const revalidator = useRevalidator();

  const [createOpen, setCreateOpen] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<DockerNetwork | null>(null);

  useEffect(() => {
    if (createFetcher.state === "idle" && createFetcher.data?.ok) {
      setCreateOpen(false);
    }
  }, [createFetcher.state, createFetcher.data]);

  const bannerError = error ?? removeFetcher.data?.error ?? null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">Network</h1>
        <div className="ml-auto flex items-center gap-2">
          <Button size="sm" disabled={!canCreate} onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            Nuova rete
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

      {networks.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <NetworkIcon />
            </EmptyMedia>
            <EmptyTitle>Nessuna rete</EmptyTitle>
            <EmptyDescription>
              {error
                ? "Docker non è raggiungibile: controlla che sia installato e in esecuzione."
                : "Crea una rete per far comunicare i container tra loro."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Nome</TableHead>
                <TableHead className="hidden sm:table-cell">Driver</TableHead>
                <TableHead className="hidden md:table-cell">Scope</TableHead>
                <TableHead className="hidden lg:table-cell">ID</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {networks.map((network) => (
                <TableRow key={network.id || network.name}>
                  <TableCell className="max-w-64 truncate font-medium">
                    <span className="inline-flex items-center gap-2">
                      {network.name}
                      {network.builtin ? (
                        <Badge variant="outline">predefinita</Badge>
                      ) : null}
                    </span>
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">{network.driver}</TableCell>
                  <TableCell className="hidden md:table-cell">{network.scope}</TableCell>
                  <TableCell className="hidden font-mono text-xs text-muted-foreground lg:table-cell">
                    {network.id || "—"}
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center justify-end">
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-8 text-destructive"
                        disabled={
                          network.builtin || !isAdmin || removeFetcher.state !== "idle"
                        }
                        onClick={() => setRemoveTarget(network)}
                      >
                        <Trash2Icon />
                        <span className="sr-only">Rimuovi {network.name}</span>
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <createFetcher.Form method="post" className="contents">
            <DialogHeader>
              <DialogTitle>Nuova rete</DialogTitle>
              <DialogDescription>
                Crea una rete docker (driver bridge) per collegare i container.
              </DialogDescription>
            </DialogHeader>
            <input type="hidden" name="intent" value="create" />
            <div className="flex flex-col gap-2">
              <Label htmlFor="network-name">Nome</Label>
              <Input
                id="network-name"
                name="name"
                autoComplete="off"
                placeholder="es. rete-backend"
                required
              />
              {createFetcher.data?.error ? (
                <p className="text-sm text-destructive">{createFetcher.data.error}</p>
              ) : null}
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
                Annulla
              </Button>
              <Button type="submit" disabled={createFetcher.state !== "idle"}>
                {createFetcher.state !== "idle" ? "Creazione…" : "Crea"}
              </Button>
            </DialogFooter>
          </createFetcher.Form>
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
              Se un container è collegato alla rete la rimozione fallirà.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removeTarget) {
                  removeFetcher.submit(
                    { intent: "remove", name: removeTarget.name },
                    { method: "post" },
                  );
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
