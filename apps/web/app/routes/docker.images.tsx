import { useEffect, useRef, useState } from "react";
import { useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import { DownloadIcon, ImageIcon, RefreshCwIcon, Trash2Icon } from "lucide-react";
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
import { DockerHubSearchDialog } from "~/components/docker-hub-search-dialog";
import { JobLogDialog } from "~/components/job-log-dialog";
import { apiFetch } from "~/lib/api";
import type { loader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/docker.images";

type DockerImage = {
  id: string;
  repository: string;
  tag: string;
  size: string;
  createdSince: string;
};

export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/docker/images");
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      images: [] as DockerImage[],
      error: body?.error ?? `impossibile leggere le immagini (HTTP ${response.status})`,
    };
  }
  const { images } = (await response.json()) as { images: DockerImage[] };
  return { images, error: null };
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");

  switch (intent) {
    case "pull": {
      const reference = String(formData.get("reference") ?? "").trim();
      if (!reference) return { error: "indica un'immagine (es. nginx:latest)" };
      const response = await apiFetch(request, "/api/docker/images/pull", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ reference }),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok || !body?.jobId) {
        return { error: body?.error ?? `pull fallito (HTTP ${response.status})` };
      }
      return { ok: true as const, jobId: body.jobId, reference, error: null };
    }
    case "remove": {
      const reference = String(formData.get("reference") ?? "");
      const response = await apiFetch(request, "/api/docker/images/remove", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ reference }),
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        return { error: body?.error ?? `rimozione fallita (HTTP ${response.status})` };
      }
      return { ok: true as const, error: null };
    }
    default:
      return { error: "azione sconosciuta" };
  }
}

/** repo:tag quando il tag esiste, altrimenti l'id: è ciò che accetta rmi. */
function imageReference(image: DockerImage): string {
  return image.tag && image.tag !== "<none>" ? `${image.repository}:${image.tag}` : image.id;
}

export default function DockerImages({ loaderData }: Route.ComponentProps) {
  const { images, error } = loaderData;

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canPull = role === "admin" || role === "operator";
  const isAdmin = role === "admin";

  const pullFetcher = useFetcher<typeof action>();
  const removeFetcher = useFetcher<typeof action>();
  const revalidator = useRevalidator();

  const [pullJobId, setPullJobId] = useState<string | null>(null);
  const [pullJobTitle, setPullJobTitle] = useState("");
  const [jobDialogOpen, setJobDialogOpen] = useState(false);
  const [hubDialogOpen, setHubDialogOpen] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<DockerImage | null>(null);
  const seenJobIdRef = useRef<string | null>(null);

  useEffect(() => {
    const data = pullFetcher.data;
    const jobId = data && "jobId" in data ? data.jobId : null;
    if (pullFetcher.state === "idle" && jobId && jobId !== seenJobIdRef.current) {
      seenJobIdRef.current = jobId;
      setPullJobId(jobId);
      setPullJobTitle(`Pull — ${data && "reference" in data ? data.reference : ""}`);
      setHubDialogOpen(false);
      setJobDialogOpen(true);
    }
  }, [pullFetcher.state, pullFetcher.data]);

  const bannerError = error ?? pullFetcher.data?.error ?? removeFetcher.data?.error ?? null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-lg font-semibold">Immagini</h1>
        <div className="ml-auto flex items-center gap-2">
          <Button size="sm" disabled={!canPull} onClick={() => setHubDialogOpen(true)}>
            <DownloadIcon data-icon="inline-start" />
            Scarica dall'Hub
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

      {images.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ImageIcon />
            </EmptyMedia>
            <EmptyTitle>Nessuna immagine</EmptyTitle>
            <EmptyDescription>
              {error
                ? "Docker non è raggiungibile: controlla che sia installato e in esecuzione."
                : "Scarica un'immagine con il pulsante «Scarica dall'Hub» qui sopra."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Repository</TableHead>
                <TableHead>Tag</TableHead>
                <TableHead className="hidden md:table-cell">ID</TableHead>
                <TableHead className="hidden sm:table-cell">Dimensione</TableHead>
                <TableHead className="hidden lg:table-cell">Creata</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {images.map((image) => (
                <TableRow key={`${image.id}-${image.repository}-${image.tag}`}>
                  <TableCell className="max-w-64 truncate font-medium">
                    {image.repository}
                  </TableCell>
                  <TableCell>{image.tag}</TableCell>
                  <TableCell className="hidden font-mono text-xs text-muted-foreground md:table-cell">
                    {image.id.replace(/^sha256:/, "").slice(0, 12)}
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">{image.size}</TableCell>
                  <TableCell className="hidden text-muted-foreground lg:table-cell">
                    {image.createdSince}
                  </TableCell>
                  <TableCell>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-8 text-destructive"
                      disabled={!isAdmin || removeFetcher.state !== "idle"}
                      onClick={() => setRemoveTarget(image)}
                    >
                      <Trash2Icon />
                      <span className="sr-only">Rimuovi {image.repository}</span>
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <DockerHubSearchDialog
        open={hubDialogOpen}
        onOpenChange={setHubDialogOpen}
        canPull={canPull}
        pulling={pullFetcher.state !== "idle"}
        onPull={(reference) => {
          pullFetcher.submit({ intent: "pull", reference }, { method: "post" });
        }}
      />

      <JobLogDialog
        open={jobDialogOpen}
        onOpenChange={setJobDialogOpen}
        jobId={pullJobId}
        title={pullJobTitle}
        pollPath="/docker/job"
        onSettled={() => revalidator.revalidate()}
      />

      <AlertDialog
        open={removeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRemoveTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Rimuovere {removeTarget ? imageReference(removeTarget) : ""}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              L'immagine verrà eliminata dal disco. Se un container la sta usando la
              rimozione fallirà.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removeTarget) {
                  removeFetcher.submit(
                    { intent: "remove", reference: imageReference(removeTarget) },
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
