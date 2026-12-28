import { useEffect, useState } from "react";
import { Link, useRevalidator, useRouteLoaderData } from "react-router";
import { ArrowLeftIcon, FileIcon, FolderIcon, LinkIcon, Trash2Icon, Undo2Icon } from "lucide-react";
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
import { Checkbox } from "~/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "~/components/ui/empty";
import { Label } from "~/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "~/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "~/components/ui/table";
import { apiFetch } from "~/lib/api";
import { startFileJob, waitFileJob } from "~/lib/archives";
import { folderHref } from "~/lib/file-tabs";
import { formatBytes } from "~/lib/format";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/files.trash";

type Item = {
  id: string;
  path: string;
  type: "directory" | "file" | "symlink" | "other";
  size: number | null;
  deletedAt: string;
  deletedBy: string;
};
type Trash = { items: Item[]; count: number; sizeBytes: number; days: number };

const DAY_CHOICES = [7, 30, 90, 365, 0];
const daysLabel = (days: number) => (days === 0 ? "mai" : days === 1 ? "dopo 1 giorno" : `dopo ${days} giorni`);
const nameOf = (item: Item) => item.path.split("/").at(-1)!;
const elements = (count: number) => `${count.toLocaleString("it-IT")} element${count === 1 ? "o" : "i"}`;

export async function clientLoader() {
  const empty: Trash = { items: [], count: 0, sizeBytes: 0, days: 0 };
  try {
    const response = await apiFetch("/api/files/trash");
    const body = (await response.json().catch(() => null)) as (Trash & { error?: string }) | null;
    if (!response.ok || !body) {
      return { trash: empty, error: body?.error ?? `lettura non riuscita (HTTP ${response.status})` };
    }
    return { trash: body as Trash, error: null };
  } catch {
    return { trash: empty, error: "server non raggiungibile" };
  }
}

async function restore(id: string, onConflict: "ask" | "rename" | "replace"): Promise<string | null> {
  const response = await apiFetch("/api/files/trash/restore", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ id, onConflict }),
  }).catch(() => {
    throw new Error("server non raggiungibile");
  });
  const body = (await response.json().catch(() => null)) as { path: string | null; error?: string } | null;
  if (!response.ok) throw new Error(body?.error ?? `ripristino non riuscito (HTTP ${response.status})`);
  return body?.path ?? null;
}

function formatDate(date: Date): string {
  return date.toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });
}

function expiry(item: Item, days: number): string {
  if (days === 0) return "mai";
  // gli orologi del server e del browser possono differire di poco
  const left = Math.min(days, Math.ceil((new Date(item.deletedAt).getTime() + days * 86_400_000 - Date.now()) / 86_400_000));
  return left <= 0 ? "a breve" : left === 1 ? "entro domani" : `tra ${left} giorni`;
}

export default function TrashPage({ loaderData }: Route.ComponentProps) {
  const { trash, error } = loaderData;
  const isAdmin = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role === "admin";
  const { revalidate } = useRevalidator();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState<"restore" | "delete" | "settings" | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [conflicts, setConflicts] = useState<Item[]>([]);
  const [deleting, setDeleting] = useState<Item[] | null>(null);

  useEffect(() => {
    setSelected((previous) => {
      const next = new Set([...previous].filter((id) => trash.items.some((item) => item.id === id)));
      return next.size === previous.size ? previous : next;
    });
  }, [trash.items]);

  const chosen = trash.items.filter((item) => selected.has(item.id));

  const restoreAll = async (items: Item[], onConflict: "ask" | "rename" | "replace") => {
    setBusy("restore");
    setFailure(null);
    setNotice(null);
    const errors: string[] = [];
    const occupied: Item[] = [];
    let restored = 0;
    // prima le cartelle che contengono le altre: ripristinate dopo troverebbero il nome occupato
    for (const item of [...items].sort((a, b) => a.path.length - b.path.length)) {
      try {
        if ((await restore(item.id, onConflict)) === null) occupied.push(item);
        else restored++;
      } catch (reason) {
        errors.push(`${nameOf(item)}: ${(reason as Error).message}`);
      }
    }
    if (errors.length > 0) setFailure(`Non ripristinati: ${errors.join("; ")}`);
    if (restored > 0) setNotice(`Ripristinat${restored === 1 ? "o" : "i"} ${elements(restored)}.`);
    setConflicts(occupied);
    await revalidate();
    setBusy(null);
  };

  const deleteAll = async (items: Item[]) => {
    setBusy("delete");
    setFailure(null);
    setNotice(null);
    try {
      const jobId = await startFileJob("trash/delete", { ids: items.map((item) => item.id) });
      if (jobId) await waitFileJob(jobId);
    } catch (reason) {
      setFailure(`Non eliminati: ${(reason as Error).message}`);
    }
    await revalidate();
    setBusy(null);
  };

  const setDays = async (days: string) => {
    setBusy("settings");
    setFailure(null);
    try {
      await startFileJob("trash/settings", { days: Number(days) });
    } catch (reason) {
      setFailure(`Impostazione non salvata: ${(reason as Error).message}`);
    }
    await revalidate();
    setBusy(null);
  };

  const dayChoices = DAY_CHOICES.includes(trash.days) ? DAY_CHOICES : [trash.days, ...DAY_CHOICES];

  return (
    <div className="flex min-w-0 flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm" asChild>
          <Link to="/files">
            <ArrowLeftIcon data-icon="inline-start" />
            File manager
          </Link>
        </Button>
        <h2 className="font-medium">Cestino</h2>
        {trash.count > 0 ? (
          <span className="text-sm text-muted-foreground tabular-nums">
            {elements(trash.count)}, {formatBytes(trash.sizeBytes)} occupati
          </span>
        ) : null}
        {error ? null : (
          <div className="ml-auto flex items-center gap-2">
            <Label htmlFor="trash-days" className="text-sm font-normal text-muted-foreground">
              Elimina da solo
            </Label>
            <Select value={String(trash.days)} onValueChange={(days) => void setDays(days)} disabled={!isAdmin || busy !== null}>
              <SelectTrigger id="trash-days" size="sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {dayChoices.map((days) => (
                  <SelectItem key={days} value={String(days)}>
                    {daysLabel(days)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2">
        <span className="text-sm text-muted-foreground tabular-nums">
          {selected.size} selezionat{selected.size === 1 ? "o" : "i"}
        </span>
        <Button
          variant="outline"
          size="sm"
          disabled={chosen.length === 0 || busy !== null}
          onClick={() => void restoreAll(chosen, "ask")}
        >
          <Undo2Icon data-icon="inline-start" />
          {busy === "restore" ? "Ripristino…" : "Ripristina"}
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="text-destructive"
          disabled={chosen.length === 0 || busy !== null}
          onClick={() => setDeleting(chosen)}
        >
          <Trash2Icon data-icon="inline-start" />
          {busy === "delete" ? "Elimino…" : "Elimina definitivamente"}
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="ml-auto text-destructive"
          disabled={trash.items.length === 0 || busy !== null}
          onClick={() => setDeleting(trash.items)}
        >
          Svuota cestino
        </Button>
      </div>

      {error ?? failure ? (
        <div role="alert" className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {error ?? failure}
        </div>
      ) : null}
      {notice ? (
        <div role="status" className="rounded-lg border bg-muted/40 px-4 py-3 text-sm">
          {notice}
        </div>
      ) : null}

      {trash.items.length === 0 ? (
        error ? null : (
          <Empty className="flex-1 rounded-xl border border-dashed">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Trash2Icon />
              </EmptyMedia>
              <EmptyTitle>Il cestino è vuoto</EmptyTitle>
              <EmptyDescription>Qui trovi ciò che elimini dal file manager, e puoi rimetterlo dov'era.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        )
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <Checkbox
                    aria-label="Seleziona tutto"
                    checked={selected.size === 0 ? false : selected.size === trash.items.length ? true : "indeterminate"}
                    onCheckedChange={(checked) =>
                      setSelected(checked === true ? new Set(trash.items.map((item) => item.id)) : new Set())
                    }
                  />
                </TableHead>
                <TableHead>Nome</TableHead>
                <TableHead className="hidden sm:table-cell">Dimensione</TableHead>
                <TableHead className="hidden md:table-cell">Eliminato</TableHead>
                <TableHead className="hidden lg:table-cell">Sparisce</TableHead>
                <TableHead className="w-24" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {trash.items.map((item) => (
                <TableRow key={item.id} data-state={selected.has(item.id) ? "selected" : undefined}>
                  <TableCell>
                    <Checkbox
                      aria-label={`Seleziona ${nameOf(item)}`}
                      checked={selected.has(item.id)}
                      onCheckedChange={(checked) =>
                        setSelected((previous) => {
                          const next = new Set(previous);
                          if (checked === true) next.add(item.id);
                          else next.delete(item.id);
                          return next;
                        })
                      }
                    />
                  </TableCell>
                  <TableCell className="max-w-0 min-w-48">
                    <div className="flex items-center gap-2 font-medium">
                      {item.type === "directory" ? (
                        <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
                      ) : item.type === "symlink" ? (
                        <LinkIcon className="size-4 shrink-0 text-muted-foreground" />
                      ) : (
                        <FileIcon className="size-4 shrink-0 text-muted-foreground" />
                      )}
                      <span className="truncate">{nameOf(item)}</span>
                    </div>
                    <Link
                      to={folderHref(item.path.slice(0, item.path.lastIndexOf("/")) || "/")}
                      title={item.path}
                      className="block truncate font-mono text-xs text-muted-foreground hover:underline"
                    >
                      {item.path.slice(0, item.path.lastIndexOf("/")) || "/"}
                    </Link>
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">{item.size === null ? "—" : formatBytes(item.size)}</TableCell>
                  <TableCell className="hidden text-muted-foreground md:table-cell">
                    {formatDate(new Date(item.deletedAt))}
                    <span className="block text-xs">da {item.deletedBy}</span>
                  </TableCell>
                  <TableCell className="hidden text-muted-foreground lg:table-cell">{expiry(item, trash.days)}</TableCell>
                  <TableCell>
                    <div className="flex justify-end">
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-8"
                        title="Ripristina"
                        disabled={busy !== null}
                        onClick={() => void restoreAll([item], "ask")}
                      >
                        <Undo2Icon />
                        <span className="sr-only">Ripristina {nameOf(item)}</span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-8 text-destructive"
                        title="Elimina definitivamente"
                        disabled={busy !== null}
                        onClick={() => setDeleting([item])}
                      >
                        <Trash2Icon />
                        <span className="sr-only">Elimina definitivamente {nameOf(item)}</span>
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {trash.count > trash.items.length ? (
            <p className="border-t px-4 py-2 text-sm text-muted-foreground">
              Sono mostrati i {trash.items.length.toLocaleString("it-IT")} più recenti di {elements(trash.count)}.
            </p>
          ) : null}
        </div>
      )}

      <AlertDialog open={conflicts.length > 0} onOpenChange={(open) => !open && setConflicts([])}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">
              {conflicts.length === 1 ? `${nameOf(conflicts[0]!)} esiste già` : `${elements(conflicts.length)} esistono già`}
            </AlertDialogTitle>
            <AlertDialogDescription className="break-words">
              Nel percorso di origine ora c'è qualcos'altro con lo stesso nome. Se lo sostituisci, quello che c'è
              adesso va nel cestino. Se tieni entrambi, a quello ripristinato si aggiunge "(ripristinato)" al nome.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction variant="outline" onClick={() => void restoreAll(conflicts, "replace")}>
              Sostituisci
            </AlertDialogAction>
            <AlertDialogAction onClick={() => void restoreAll(conflicts, "rename")}>Tieni entrambi</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">
              Eliminare definitivamente {deleting?.length === 1 ? nameOf(deleting[0]!) : elements(deleting?.length ?? 0)}?
            </AlertDialogTitle>
            <AlertDialogDescription>L'operazione non può essere annullata.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => deleting && void deleteAll(deleting)}>
              Elimina definitivamente
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
