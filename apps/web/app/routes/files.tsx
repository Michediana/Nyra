import { Fragment, useEffect, useRef, useState } from "react";
import { Link, redirect, useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import {
  ClipboardPasteIcon,
  CopyIcon,
  DownloadIcon,
  FileIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  FolderUpIcon,
  ImageIcon,
  LinkIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  ScissorsIcon,
  Trash2Icon,
  UploadIcon,
  XIcon,
} from "lucide-react";
import { FileWorkbench, fileKind, type WorkbenchFile } from "~/components/file-workbench";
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
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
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
  DropdownMenuGroup,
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
import { apiFetch } from "~/lib/api";
import { folderHref, lastFolder, useFileTabs } from "~/lib/file-tabs";
import { formatBytes } from "~/lib/format";
import { readDrop, readInput, startUpload, topLevelNames, useUploads, type Picked } from "~/lib/uploads";
import { cn } from "~/lib/utils";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/files";

type FileEntry = {
  name: string;
  type: "directory" | "file" | "symlink" | "other";
  size: number | null;
  modifiedAt: string;
  permissions: string;
};

type Clipboard = { mode: "copy" | "cut"; sources: string[] };

function normalizePath(raw: string | null): string {
  if (!raw || !raw.startsWith("/")) {
    return "/";
  }
  return raw !== "/" && raw.endsWith("/") ? raw.slice(0, -1) : raw;
}

function entryPath(path: string, name: string): string {
  return path === "/" ? `/${name}` : `${path}/${name}`;
}

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const url = new URL(request.url);
  if (!url.searchParams.has("path")) {
    const last = lastFolder();
    if (last && last !== "/") {
      return redirect(folderHref(last));
    }
  }
  const path = normalizePath(url.searchParams.get("path"));
  const response = await apiFetch(`/api/files/list?path=${encodeURIComponent(path)}`,
  );
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      path,
      entries: [] as FileEntry[],
      error: body?.error ?? `impossibile leggere la cartella (HTTP ${response.status})`,
    };
  }
  const { entries } = (await response.json()) as { entries: FileEntry[] };
  return { path, entries, error: null };
}

function jsonPost(body: unknown): RequestInit {
  return {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(body),
  };
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");
  const path = normalizePath(
    typeof formData.get("path") === "string" ? (formData.get("path") as string) : null,
  );

  let response: Response;
  switch (intent) {
    case "mkdir": {
      const name = String(formData.get("name") ?? "").trim();
      if (!name) return { error: "il nome della cartella è obbligatorio" };
      response = await apiFetch("/api/files/mkdir", jsonPost({ path, name }));
      break;
    }
    case "rename": {
      const target = String(formData.get("target") ?? "");
      const newName = String(formData.get("newName") ?? "").trim();
      if (!newName) return { error: "il nuovo nome è obbligatorio" };
      response = await apiFetch("/api/files/rename",
        jsonPost({ path: target, newName }),
      );
      break;
    }
    case "delete": {
      const target = String(formData.get("target") ?? "");
      response = await apiFetch("/api/files/delete", jsonPost({ path: target }));
      break;
    }
    case "bulk-delete": {
      const targets = JSON.parse(String(formData.get("targets") ?? "[]")) as string[];
      const errors: string[] = [];
      for (const target of targets) {
        const res = await apiFetch("/api/files/delete", jsonPost({ path: target }));
        if (!res.ok) {
          const body = (await res.json().catch(() => null)) as { error?: string } | null;
          errors.push(`${target.split("/").at(-1)}: ${body?.error ?? `HTTP ${res.status}`}`);
        }
      }
      return errors.length > 0
        ? { error: `non eliminati — ${errors.join("; ")}` }
        : { ok: true as const, error: null };
    }
    case "paste": {
      const endpoint =
        formData.get("mode") === "cut" ? "/api/files/move" : "/api/files/copy";
      const sources = JSON.parse(String(formData.get("sources") ?? "[]")) as string[];
      const errors: string[] = [];
      for (const source of sources) {
        const res = await apiFetch(endpoint,
          jsonPost({ source, destinationDir: path }),
        );
        if (!res.ok) {
          const body = (await res.json().catch(() => null)) as { error?: string } | null;
          errors.push(`${source.split("/").at(-1)}: ${body?.error ?? `HTTP ${res.status}`}`);
        }
      }
      return errors.length > 0
        ? { error: `non incollati — ${errors.join("; ")}` }
        : { ok: true as const, error: null };
    }
    default:
      return { error: "azione sconosciuta" };
  }

  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return { error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
  }
  return { ok: true as const, error: null };
}

function formatDate(iso: string): string {
  if (!iso) {
    return "—";
  }
  return new Date(iso).toLocaleString("it-IT", {
    dateStyle: "medium",
    timeStyle: "short",
  });
}

export default function Files({ loaderData }: Route.ComponentProps) {
  const { path, entries, error } = loaderData;
  const segments = path === "/" ? [] : path.slice(1).split("/");

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canWrite = role === "admin" || role === "operator";

  const mkdirFetcher = useFetcher<typeof clientAction>();
  const renameFetcher = useFetcher<typeof clientAction>();
  const deleteFetcher = useFetcher<typeof clientAction>();
  const bulkDeleteFetcher = useFetcher<typeof clientAction>();
  const pasteFetcher = useFetcher<typeof clientAction>();

  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<FileEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FileEntry | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);
  /** In attesa di conferma: alcuni nomi esistono già nella cartella. */
  const [replacing, setReplacing] = useState<{ path: string; picked: Picked; names: string[] } | null>(null);
  const [dragging, setDragging] = useState(false);
  const { tabs, active, select, openTab, closeTab } = useFileTabs(path);
  const tabState = { tab: active };

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [clipboard, setClipboard] = useState<Clipboard | null>(null);
  const [bulkDeleteOpen, setBulkDeleteOpen] = useState(false);
  const [workbenchOpen, setWorkbenchOpen] = useState(false);
  const [workbenchFile, setWorkbenchFile] = useState<WorkbenchFile | null>(null);

  // cambio cartella: la selezione riparte da zero
  useEffect(() => {
    setSelected(new Set());
  }, [path]);

  // dopo una revalidation, le entry selezionate potrebbero non esistere più
  useEffect(() => {
    setSelected((prev) => {
      const next = new Set([...prev].filter((name) => entries.some((e) => e.name === name)));
      return next.size === prev.size ? prev : next;
    });
  }, [entries]);

  useEffect(() => {
    if (bulkDeleteFetcher.state === "idle" && bulkDeleteFetcher.data?.ok) {
      setBulkDeleteOpen(false);
    }
  }, [bulkDeleteFetcher.state, bulkDeleteFetcher.data]);

  // dopo un taglia+incolla riuscito la clipboard non è più valida
  useEffect(() => {
    if (pasteFetcher.state === "idle" && pasteFetcher.data?.ok) {
      setClipboard((prev) => (prev?.mode === "cut" ? null : prev));
    }
  }, [pasteFetcher.state, pasteFetcher.data]);

  const toggleSelected = (name: string, checked: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(name);
      } else {
        next.delete(name);
      }
      return next;
    });
  };

  const selectedPaths = () => [...selected].map((name) => entryPath(path, name));

  const stashClipboard = (mode: Clipboard["mode"]) => {
    setClipboard({ mode, sources: selectedPaths() });
    setSelected(new Set());
  };

  useEffect(() => {
    if (mkdirFetcher.state === "idle" && mkdirFetcher.data?.ok) {
      setNewFolderOpen(false);
    }
  }, [mkdirFetcher.state, mkdirFetcher.data]);

  useEffect(() => {
    if (renameFetcher.state === "idle" && renameFetcher.data?.ok) {
      setRenameTarget(null);
    }
  }, [renameFetcher.state, renameFetcher.data]);

  // a caricamenti finiti la cartella aperta va riletta
  const { finished } = useUploads();
  const seenFinished = useRef(finished);
  const { revalidate } = useRevalidator();
  useEffect(() => {
    if (seenFinished.current !== finished) {
      seenFinished.current = finished;
      void revalidate();
    }
  }, [finished, revalidate]);

  const upload = (picked: Picked) => {
    const incoming = topLevelNames(picked);
    if (incoming.size === 0) return;
    const names = entries.filter((entry) => incoming.has(entry.name)).map((entry) => entry.name);
    if (names.length > 0) {
      setReplacing({ path, picked, names });
    } else {
      startUpload(path, picked);
    }
  };
  const uploadRef = useRef(upload);
  uploadRef.current = upload;

  // Si può trascinare in qualsiasi punto della pagina. Senza preventDefault il
  // browser aprirebbe il file al posto del pannello.
  useEffect(() => {
    const withFiles = (event: DragEvent) => event.dataTransfer?.types.includes("Files") ?? false;
    const over = (event: DragEvent) => {
      if (!withFiles(event)) return;
      event.preventDefault();
      event.dataTransfer!.dropEffect = canWrite ? "copy" : "none";
      setDragging(canWrite);
    };
    const leave = (event: DragEvent) => {
      if (event.relatedTarget === null) setDragging(false); // uscito dalla finestra
    };
    const drop = (event: DragEvent) => {
      if (!withFiles(event)) return;
      event.preventDefault();
      setDragging(false);
      if (!canWrite) return;
      setUploadError(null);
      readDrop(event.dataTransfer!).then(
        (picked) => uploadRef.current(picked),
        () => setUploadError("impossibile leggere i file trascinati"),
      );
    };
    window.addEventListener("dragover", over);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragover", over);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", drop);
    };
  }, [canWrite]);

  const bannerError =
    error ??
    uploadError ??
    deleteFetcher.data?.error ??
    bulkDeleteFetcher.data?.error ??
    pasteFetcher.data?.error ??
    null;
  const busyBulk = bulkDeleteFetcher.state !== "idle" || pasteFetcher.state !== "idle";

  return (
    <div className="flex min-w-0 flex-1 flex-col gap-4">
      {dragging ? (
        <div className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-background/80 p-6">
          <div className="flex flex-col items-center gap-2 rounded-xl border-2 border-dashed border-primary bg-popover px-10 py-8 text-center">
            <UploadIcon className="size-8 text-primary" />
            <p className="font-medium">Rilascia per caricare</p>
            <p className="font-mono text-sm break-all text-muted-foreground">{path}</p>
          </div>
        </div>
      ) : null}
      <div className="flex items-end border-b">
        <div role="tablist" aria-label="Cartelle aperte" className="flex min-w-0 overflow-x-auto">
          {tabs.map((tab) => (
            <div
              key={tab.id}
              className={cn(
                "flex shrink-0 items-center border-b-2 border-transparent text-muted-foreground",
                tab.id === active && "border-primary text-foreground",
              )}
              onAuxClick={(event) => {
                if (event.button === 1) closeTab(tab.id);
              }}
            >
              <button
                type="button"
                role="tab"
                aria-selected={tab.id === active}
                title={tab.path}
                className="flex items-center gap-2 py-2 pr-1 pl-3 text-sm hover:text-foreground"
                onClick={() => {
                  if (tab.id !== active) select(tab);
                }}
              >
                <FolderIcon className="size-4" />
                <span className="max-w-40 truncate">{tab.path === "/" ? "/" : tab.path.split("/").at(-1)}</span>
              </button>
              {tabs.length > 1 ? (
                <Button variant="ghost" size="icon" className="size-6" onClick={() => closeTab(tab.id)}>
                  <XIcon />
                  <span className="sr-only">Chiudi scheda {tab.path}</span>
                </Button>
              ) : (
                <span className="w-2" />
              )}
            </div>
          ))}
        </div>
        <Button variant="ghost" size="icon" className="mb-1 ml-1 size-8 shrink-0" onClick={() => openTab(path)}>
          <PlusIcon />
          <span className="sr-only">Nuova scheda</span>
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              {segments.length === 0 ? (
                <BreadcrumbPage>/</BreadcrumbPage>
              ) : (
                <BreadcrumbLink asChild>
                  <Link to={folderHref("/")} state={tabState}>/</Link>
                </BreadcrumbLink>
              )}
            </BreadcrumbItem>
            {segments.map((segment, index) => {
              const target = `/${segments.slice(0, index + 1).join("/")}`;
              const isLast = index === segments.length - 1;
              // il separatore è un <li> a sé: dentro BreadcrumbItem (anch'esso
              // <li>) produrrebbe HTML invalido e un mismatch di idratazione
              return (
                <Fragment key={target}>
                  <BreadcrumbSeparator />
                  <BreadcrumbItem>
                    {isLast ? (
                      <BreadcrumbPage>{segment}</BreadcrumbPage>
                    ) : (
                      <BreadcrumbLink asChild>
                        <Link to={folderHref(target)} state={tabState}>{segment}</Link>
                      </BreadcrumbLink>
                    )}
                  </BreadcrumbItem>
                </Fragment>
              );
            })}
          </BreadcrumbList>
        </Breadcrumb>
        <div className="ml-auto flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={!canWrite}
            onClick={() => setNewFolderOpen(true)}
          >
            <FolderPlusIcon data-icon="inline-start" />
            Nuova cartella
          </Button>
          {[fileInputRef, folderInputRef].map((ref, index) => (
            <input
              key={index}
              ref={ref}
              type="file"
              multiple
              className="hidden"
              {...(index === 1 ? { webkitdirectory: "" } : {})}
              onChange={(event) => {
                const picked = readInput(event.currentTarget.files!);
                event.currentTarget.value = ""; // per poter riscegliere lo stesso file
                setUploadError(null);
                upload(picked);
              }}
            />
          ))}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button size="sm" disabled={!canWrite}>
                <UploadIcon data-icon="inline-start" />
                Carica
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={() => fileInputRef.current?.click()}>
                <FileIcon />
                File
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => folderInputRef.current?.click()}>
                <FolderUpIcon />
                Cartella
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2">
        <span className="text-sm text-muted-foreground tabular-nums">
          {selected.size} selezionat{selected.size === 1 ? "o" : "i"}
        </span>
        <Button
          variant="outline"
          size="sm"
          disabled={!canWrite || selected.size === 0 || busyBulk}
          onClick={() => stashClipboard("copy")}
        >
          <CopyIcon data-icon="inline-start" />
          Copia
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!canWrite || selected.size === 0 || busyBulk}
          onClick={() => stashClipboard("cut")}
        >
          <ScissorsIcon data-icon="inline-start" />
          Taglia
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="text-destructive"
          disabled={!canWrite || selected.size === 0 || busyBulk}
          onClick={() => setBulkDeleteOpen(true)}
        >
          <Trash2Icon data-icon="inline-start" />
          Elimina
        </Button>
        {clipboard ? (
          <>
            <Button
              size="sm"
              disabled={!canWrite || busyBulk}
              onClick={() => {
                pasteFetcher.submit(
                  {
                    intent: "paste",
                    mode: clipboard.mode,
                    sources: JSON.stringify(clipboard.sources),
                    path,
                  },
                  { method: "post" },
                );
              }}
            >
              <ClipboardPasteIcon data-icon="inline-start" />
              {pasteFetcher.state !== "idle"
                ? "Incollo…"
                : `Incolla ${clipboard.sources.length} (${clipboard.mode === "copy" ? "copia" : "taglia"})`}
            </Button>
            <Button
              variant="ghost"
              size="icon"
              className="size-8"
              disabled={busyBulk}
              onClick={() => setClipboard(null)}
            >
              <XIcon />
              <span className="sr-only">Svuota appunti</span>
            </Button>
          </>
        ) : null}
      </div>

      {bannerError ? (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {bannerError}
        </div>
      ) : null}

      {entries.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <FolderIcon />
            </EmptyMedia>
            <EmptyTitle>Cartella vuota</EmptyTitle>
            <EmptyDescription>
              Non ci sono file in {path}. Trascina qui file e cartelle, oppure usa Carica.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <Checkbox
                    aria-label="Seleziona tutto"
                    checked={
                      selected.size === 0
                        ? false
                        : selected.size === entries.length
                          ? true
                          : "indeterminate"
                    }
                    onCheckedChange={(checked) => {
                      setSelected(
                        checked === true ? new Set(entries.map((e) => e.name)) : new Set(),
                      );
                    }}
                  />
                </TableHead>
                <TableHead>Nome</TableHead>
                <TableHead className="hidden md:table-cell">Permessi</TableHead>
                <TableHead className="hidden sm:table-cell">Dimensione</TableHead>
                <TableHead className="hidden lg:table-cell">Ultima modifica</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((entry) => (
                <TableRow key={entry.name} data-state={selected.has(entry.name) ? "selected" : undefined}>
                  <TableCell>
                    <Checkbox
                      aria-label={`Seleziona ${entry.name}`}
                      checked={selected.has(entry.name)}
                      onCheckedChange={(checked) => toggleSelected(entry.name, checked === true)}
                    />
                  </TableCell>
                  <TableCell>
                    {entry.type === "directory" ? (
                      <Link
                        to={folderHref(entryPath(path, entry.name))}
                        state={tabState}
                        onAuxClick={(event) => {
                          if (event.button !== 1) return;
                          event.preventDefault();
                          openTab(entryPath(path, entry.name), true);
                        }}
                        className="flex items-center gap-2 font-medium hover:underline"
                      >
                        <FolderIcon className="size-4 text-muted-foreground" />
                        {entry.name}
                      </Link>
                    ) : entry.type === "file" ? (
                      <button
                        type="button"
                        onClick={() => {
                          setWorkbenchFile({ path: entryPath(path, entry.name), name: entry.name });
                          setWorkbenchOpen(true);
                        }}
                        className="flex items-center gap-2 font-medium hover:underline"
                      >
                        {fileKind(entry.name) === "image" ? (
                          <ImageIcon className="size-4 text-muted-foreground" />
                        ) : entry.name.endsWith(".log") || entry.name.endsWith(".md") ? (
                          <FileTextIcon className="size-4 text-muted-foreground" />
                        ) : (
                          <FileIcon className="size-4 text-muted-foreground" />
                        )}
                        {entry.name}
                      </button>
                    ) : (
                      <span className="flex items-center gap-2">
                        {entry.type === "symlink" ? (
                          <LinkIcon className="size-4 text-muted-foreground" />
                        ) : (
                          <FileIcon className="size-4 text-muted-foreground" />
                        )}
                        {entry.name}
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="hidden font-mono text-xs text-muted-foreground md:table-cell">
                    {entry.permissions || "—"}
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">
                    {entry.type === "directory" ? (
                      <Badge variant="outline">cartella</Badge>
                    ) : entry.type === "symlink" ? (
                      <Badge variant="outline">symlink</Badge>
                    ) : (
                      entry.size === null ? "—" : formatBytes(entry.size)
                    )}
                  </TableCell>
                  <TableCell className="hidden text-muted-foreground lg:table-cell">
                    {formatDate(entry.modifiedAt)}
                  </TableCell>
                  <TableCell>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon" className="size-8">
                          <MoreHorizontalIcon />
                          <span className="sr-only">Azioni per {entry.name}</span>
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          {entry.type === "directory" ? (
                            <DropdownMenuItem onSelect={() => openTab(entryPath(path, entry.name))}>
                              <PlusIcon />
                              Apri in una nuova scheda
                            </DropdownMenuItem>
                          ) : null}
                          {entry.type === "file" ? (
                            <DropdownMenuItem asChild>
                              <a
                                href={`/api/files/download?path=${encodeURIComponent(
                                  entryPath(path, entry.name),
                                )}`}
                                download={entry.name}
                              >
                                <DownloadIcon />
                                Scarica
                              </a>
                            </DropdownMenuItem>
                          ) : null}
                          <DropdownMenuItem
                            disabled={!canWrite}
                            onSelect={() => setRenameTarget(entry)}
                          >
                            <PencilIcon />
                            Rinomina
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                        <DropdownMenuSeparator />
                        <DropdownMenuGroup>
                          <DropdownMenuItem
                            variant="destructive"
                            disabled={!canWrite}
                            onSelect={() => setDeleteTarget(entry)}
                          >
                            <Trash2Icon />
                            Elimina
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <AlertDialog
        open={replacing !== null}
        onOpenChange={(open) => {
          if (!open) setReplacing(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {replacing?.names.length === 1
                ? `${replacing.names[0]} esiste già`
                : `${replacing?.names.length ?? 0} elementi esistono già`}
            </AlertDialogTitle>
            <AlertDialogDescription className="break-words">
              {replacing && replacing.names.length > 1
                ? `${replacing.names.slice(0, 5).join(", ")}${replacing.names.length > 5 ? "…" : ""}. `
                : ""}
              I file con lo stesso nome vengono sostituiti. Nelle cartelle gli altri file restano.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (replacing) startUpload(replacing.path, replacing.picked);
              }}
            >
              Sostituisci
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <Dialog open={newFolderOpen} onOpenChange={setNewFolderOpen}>
        <DialogContent>
          <mkdirFetcher.Form method="post" className="contents">
            <DialogHeader>
              <DialogTitle>Nuova cartella</DialogTitle>
              <DialogDescription>Crea una cartella in {path}.</DialogDescription>
            </DialogHeader>
            <input type="hidden" name="intent" value="mkdir" />
            <input type="hidden" name="path" value={path} />
            <div className="flex flex-col gap-2">
              <Label htmlFor="new-folder-name">Nome</Label>
              <Input id="new-folder-name" name="name" autoComplete="off" required />
              {mkdirFetcher.data?.error ? (
                <p className="text-sm text-destructive">{mkdirFetcher.data.error}</p>
              ) : null}
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setNewFolderOpen(false)}
              >
                Annulla
              </Button>
              <Button type="submit" disabled={mkdirFetcher.state !== "idle"}>
                {mkdirFetcher.state !== "idle" ? "Creazione…" : "Crea"}
              </Button>
            </DialogFooter>
          </mkdirFetcher.Form>
        </DialogContent>
      </Dialog>

      <Dialog
        open={renameTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRenameTarget(null);
        }}
      >
        <DialogContent>
          {renameTarget ? (
            <renameFetcher.Form method="post" className="contents">
              <DialogHeader>
                <DialogTitle>Rinomina</DialogTitle>
                <DialogDescription>
                  Nuovo nome per {renameTarget.name}.
                </DialogDescription>
              </DialogHeader>
              <input type="hidden" name="intent" value="rename" />
              <input type="hidden" name="target" value={entryPath(path, renameTarget.name)} />
              <div className="flex flex-col gap-2">
                <Label htmlFor="rename-new-name">Nome</Label>
                <Input
                  id="rename-new-name"
                  name="newName"
                  defaultValue={renameTarget.name}
                  autoComplete="off"
                  required
                />
                {renameFetcher.data?.error ? (
                  <p className="text-sm text-destructive">{renameFetcher.data.error}</p>
                ) : null}
              </div>
              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => setRenameTarget(null)}>
                  Annulla
                </Button>
                <Button type="submit" disabled={renameFetcher.state !== "idle"}>
                  {renameFetcher.state !== "idle" ? "Rinomina…" : "Rinomina"}
                </Button>
              </DialogFooter>
            </renameFetcher.Form>
          ) : null}
        </DialogContent>
      </Dialog>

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
              {deleteTarget?.type === "directory"
                ? "La cartella verrà eliminata solo se vuota."
                : "L'operazione non può essere annullata."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleteTarget) {
                  deleteFetcher.submit(
                    { intent: "delete", target: entryPath(path, deleteTarget.name) },
                    { method: "post" },
                  );
                }
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={bulkDeleteOpen} onOpenChange={setBulkDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Eliminare {selected.size} element{selected.size === 1 ? "o" : "i"}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              Le cartelle verranno eliminate solo se vuote. L'operazione non può essere
              annullata.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                bulkDeleteFetcher.submit(
                  { intent: "bulk-delete", targets: JSON.stringify(selectedPaths()) },
                  { method: "post" },
                );
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <FileWorkbench
        open={workbenchOpen}
        onOpenChange={setWorkbenchOpen}
        initialFile={workbenchFile}
        canWrite={canWrite}
      />
    </div>
  );
}
