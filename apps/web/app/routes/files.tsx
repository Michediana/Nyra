import { Fragment, useEffect, useRef, useState } from "react";
import { Link, useFetcher, useRouteLoaderData } from "react-router";
import {
  ClipboardPasteIcon,
  CopyIcon,
  DownloadIcon,
  FileIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  ImageIcon,
  LinkIcon,
  MoreHorizontalIcon,
  PencilIcon,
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
import type { loader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/files";

type FileEntry = {
  name: string;
  type: "directory" | "file" | "symlink" | "other";
  size: number | null;
  modifiedAt: string;
  permissions: string;
};

// Deve combaciare con MAX_FS_FILE_BYTES di @nyra/protocol (limite del framing
// verso l'agent); duplicato qui per non trascinare zod nel bundle client.
const MAX_UPLOAD_BYTES = 5 * 1024 * 1024;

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

export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const path = normalizePath(url.searchParams.get("path"));
  const response = await apiFetch(
    request,
    `/api/files/list?path=${encodeURIComponent(path)}`,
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

export async function action({ request }: Route.ActionArgs) {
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
      response = await apiFetch(request, "/api/files/mkdir", jsonPost({ path, name }));
      break;
    }
    case "rename": {
      const target = String(formData.get("target") ?? "");
      const newName = String(formData.get("newName") ?? "").trim();
      if (!newName) return { error: "il nuovo nome è obbligatorio" };
      response = await apiFetch(
        request,
        "/api/files/rename",
        jsonPost({ path: target, newName }),
      );
      break;
    }
    case "delete": {
      const target = String(formData.get("target") ?? "");
      response = await apiFetch(request, "/api/files/delete", jsonPost({ path: target }));
      break;
    }
    case "bulk-delete": {
      const targets = JSON.parse(String(formData.get("targets") ?? "[]")) as string[];
      const errors: string[] = [];
      for (const target of targets) {
        const res = await apiFetch(request, "/api/files/delete", jsonPost({ path: target }));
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
        const res = await apiFetch(
          request,
          endpoint,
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
    case "upload": {
      const file = formData.get("file");
      if (!(file instanceof File) || file.size === 0) {
        return { error: "nessun file selezionato" };
      }
      if (file.size > MAX_UPLOAD_BYTES) {
        return { error: `il file supera il limite di ${MAX_UPLOAD_BYTES / 1024} KB` };
      }
      const contentBase64 = Buffer.from(await file.arrayBuffer()).toString("base64");
      response = await apiFetch(
        request,
        "/api/files/upload",
        jsonPost({ path, name: file.name, contentBase64 }),
      );
      break;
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

function formatSize(bytes: number | null): string {
  if (bytes === null) {
    return "—";
  }
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(1)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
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

function entryHref(path: string, name: string): string {
  return `/files?path=${encodeURIComponent(entryPath(path, name))}`;
}

export default function Files({ loaderData }: Route.ComponentProps) {
  const { path, entries, error } = loaderData;
  const segments = path === "/" ? [] : path.slice(1).split("/");

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canWrite = role === "admin" || role === "operator";

  const mkdirFetcher = useFetcher<typeof action>();
  const renameFetcher = useFetcher<typeof action>();
  const deleteFetcher = useFetcher<typeof action>();
  const uploadFetcher = useFetcher<typeof action>();
  const bulkDeleteFetcher = useFetcher<typeof action>();
  const pasteFetcher = useFetcher<typeof action>();

  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<FileEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FileEntry | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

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

  useEffect(() => {
    if (uploadFetcher.state === "idle" && fileInputRef.current) {
      fileInputRef.current.value = "";
    }
  }, [uploadFetcher.state]);

  const bannerError =
    error ??
    uploadError ??
    uploadFetcher.data?.error ??
    deleteFetcher.data?.error ??
    bulkDeleteFetcher.data?.error ??
    pasteFetcher.data?.error ??
    null;
  const busyBulk = bulkDeleteFetcher.state !== "idle" || pasteFetcher.state !== "idle";

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              {segments.length === 0 ? (
                <BreadcrumbPage>/</BreadcrumbPage>
              ) : (
                <BreadcrumbLink asChild>
                  <Link to="/files">/</Link>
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
                        <Link to={`/files?path=${encodeURIComponent(target)}`}>{segment}</Link>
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
          <uploadFetcher.Form method="post" encType="multipart/form-data">
            <input type="hidden" name="intent" value="upload" />
            <input type="hidden" name="path" value={path} />
            <input
              ref={fileInputRef}
              type="file"
              name="file"
              className="hidden"
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                if (!file) return;
                if (file.size > MAX_UPLOAD_BYTES) {
                  setUploadError(
                    `"${file.name}" supera il limite di ${MAX_UPLOAD_BYTES / 1024} KB`,
                  );
                  event.currentTarget.value = "";
                  return;
                }
                setUploadError(null);
                uploadFetcher.submit(event.currentTarget.form);
              }}
            />
            <Button
              type="button"
              size="sm"
              disabled={!canWrite || uploadFetcher.state !== "idle"}
              onClick={() => fileInputRef.current?.click()}
            >
              <UploadIcon data-icon="inline-start" />
              {uploadFetcher.state !== "idle" ? "Caricamento…" : "Carica"}
            </Button>
          </uploadFetcher.Form>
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
              Non ci sono file in {path}. Carica un file o crea una cartella.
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
                        to={entryHref(path, entry.name)}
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
                      formatSize(entry.size)
                    )}
                  </TableCell>
                  {/* toLocaleString differisce tra Node (SSR) e browser: il
                      mismatch di idratazione qui è atteso e innocuo */}
                  <TableCell
                    suppressHydrationWarning
                    className="hidden text-muted-foreground lg:table-cell"
                  >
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
                          {entry.type === "file" ? (
                            <DropdownMenuItem asChild>
                              <a
                                href={`/files/download?path=${encodeURIComponent(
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
