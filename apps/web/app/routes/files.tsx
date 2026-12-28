import { Fragment, useEffect, useRef, useState, type MouseEvent } from "react";
import { Link, redirect, useFetcher, useNavigate, useRevalidator, useRouteLoaderData } from "react-router";
import {
  CalculatorIcon,
  ClipboardPasteIcon,
  CopyIcon,
  DownloadIcon,
  FileIcon,
  FileTextIcon,
  FolderArchiveIcon,
  FolderIcon,
  FolderOpenIcon,
  FolderPlusIcon,
  FolderUpIcon,
  ImageIcon,
  KeyRoundIcon,
  LinkIcon,
  MoreHorizontalIcon,
  PackageOpenIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  ScissorsIcon,
  SquareDashedMousePointerIcon,
  StarIcon,
  StarOffIcon,
  Trash2Icon,
  UploadIcon,
  XIcon,
} from "lucide-react";
import { FileCompressDialog } from "~/components/file-compress-dialog";
import { FileFavorites } from "~/components/file-favorites";
import { FilePermissionsDialog, type PermissionTarget } from "~/components/file-permissions-dialog";
import { FileWorkbench, fileKind, type WorkbenchFile } from "~/components/file-workbench";
import { JobLogDialog } from "~/components/job-log-dialog";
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
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "~/components/ui/context-menu";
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
import { apiFetch } from "~/lib/api";
import { isArchive, startFileJob, waitFileJob, type FileJob } from "~/lib/archives";
import { addFavorites, loadFavorites, relocateFavorites, removeFavorites, type Favorite } from "~/lib/favorites";
import { folderHref, lastFolder, useFileTabs } from "~/lib/file-tabs";
import { useFolderSizes, type FolderSize } from "~/lib/folder-sizes";
import { formatBytes } from "~/lib/format";
import { useMarquee } from "~/lib/marquee";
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
  owner: string | null;
  group: string | null;
};

type DeleteTarget = { path: string; recursive: boolean };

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
  const [response, favorites] = await Promise.all([
    apiFetch(`/api/files/list?path=${encodeURIComponent(path)}`),
    loadFavorites(),
  ]);
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      path,
      entries: [] as FileEntry[],
      trash: false,
      favorites,
      error: body?.error ?? `impossibile leggere la cartella (HTTP ${response.status})`,
    };
  }
  const { entries, trash } = (await response.json()) as { entries: FileEntry[]; trash: boolean };
  return { path, entries, trash, favorites, error: null };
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
      if (response.ok) {
        await relocateFavorites(target, target.slice(0, target.lastIndexOf("/") + 1) + newName);
      }
      break;
    }
    case "delete": {
      const targets = JSON.parse(String(formData.get("targets") ?? "[]")) as DeleteTarget[];
      const errors: string[] = [];
      const permanent = formData.get("permanent") === "true";
      for (const target of targets) {
        try {
          const jobId = permanent
            ? await startFileJob("delete", target)
            : await startFileJob("trash", { path: target.path });
          if (jobId) await waitFileJob(jobId);
        } catch (reason) {
          errors.push(`${target.path.split("/").at(-1)}: ${(reason as Error).message}`);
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
        } else if (formData.get("mode") === "cut") {
          await relocateFavorites(source, entryPath(path, source.split("/").at(-1)!));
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

/** Una cartella mostra la dimensione solo su richiesta: per saperla vanno letti tutti i file. */
function FolderSizeCell({ size, name, onCalculate }: { size?: FolderSize; name: string; onCalculate: () => void }) {
  if (size?.state === "pending") return <span className="text-muted-foreground">Calcolo…</span>;
  const done = size?.state === "done";
  return (
    <Button
      variant="ghost"
      size="sm"
      className={cn("-ml-2 h-7 px-2 font-normal", !done && "text-muted-foreground")}
      title={size?.state === "error" ? size.error : done ? "Ricalcola" : `Calcola la dimensione di ${name}`}
      onClick={onCalculate}
    >
      {done ? `${size.complete ? "" : "oltre "}${formatBytes(size.sizeBytes)}` : size ? "Non riuscito" : "Calcola"}
    </Button>
  );
}

export default function Files({ loaderData }: Route.ComponentProps) {
  const { path, entries, trash, favorites, error } = loaderData;
  const segments = path === "/" ? [] : path.slice(1).split("/");

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const canWrite = role === "admin" || role === "operator";

  const mkdirFetcher = useFetcher<typeof clientAction>();
  const renameFetcher = useFetcher<typeof clientAction>();
  const deleteFetcher = useFetcher<typeof clientAction>();
  const pasteFetcher = useFetcher<typeof clientAction>();

  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<FileEntry | null>(null);
  const [deleteTargets, setDeleteTargets] = useState<FileEntry[] | null>(null);
  const [deletePermanent, setDeletePermanent] = useState(false);
  const [deleteConfirmed, setDeleteConfirmed] = useState(false);
  const [favoriteError, setFavoriteError] = useState<string | null>(null);
  const { sizes, calculate } = useFolderSizes(path);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);
  /** In attesa di conferma: alcuni nomi esistono già nella cartella. */
  const [replacing, setReplacing] = useState<{ path: string; picked: Picked; names: string[] } | null>(null);
  const [dragging, setDragging] = useState(false);
  const [extractError, setExtractError] = useState<string | null>(null);
  const [extractConflict, setExtractConflict] = useState<{ archive: string; names: string[]; count: number } | null>(null);
  const [permissionTargets, setPermissionTargets] = useState<PermissionTarget[] | null>(null);
  const [compressing, setCompressing] = useState<string[] | null>(null);
  /** Estrazione (archive è il suo percorso) o compressione in corso. */
  const [archiveJob, setArchiveJob] = useState<{ jobId: string; title: string; archive?: string } | null>(null);
  const [archiveJobOpen, setArchiveJobOpen] = useState(false);
  const { tabs, active, select, openTab, closeTab } = useFileTabs(path);
  const tabState = { tab: active };

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [clipboard, setClipboard] = useState<Clipboard | null>(null);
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

  const selectedEntries = entries.filter((entry) => selected.has(entry.name));

  const stashClipboard = (mode: Clipboard["mode"], targets: FileEntry[]) => {
    setClipboard({ mode, sources: targets.map((entry) => entryPath(path, entry.name)) });
    setSelected(new Set());
  };

  const paste = () => {
    if (!clipboard) return;
    void pasteFetcher.submit(
      { intent: "paste", mode: clipboard.mode, sources: JSON.stringify(clipboard.sources), path },
      { method: "post" },
    );
  };

  /** Dove il cestino non arriva (volumi Docker, altri dischi) si può solo eliminare per sempre. */
  const askDelete = (targets: FileEntry[], permanent = !trash) => {
    setDeletePermanent(permanent);
    setDeleteConfirmed(false);
    setDeleteTargets(targets);
  };

  const openFile = (file: WorkbenchFile) => {
    setWorkbenchFile(file);
    setWorkbenchOpen(true);
  };

  const isFavorite = (target: string) => favorites.some((favorite) => favorite.path === target);
  const toggleFavorites = async (items: Favorite[]) => {
    setFavoriteError(null);
    try {
      if (items.every((item) => isFavorite(item.path))) await removeFavorites(items.map((item) => item.path));
      else await addFavorites(items);
    } catch (reason) {
      setFavoriteError((reason as Error).message);
    }
    void revalidate();
  };

  const areaRef = useRef<HTMLDivElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const startMarquee = useMarquee(areaRef, boxRef, selected, setSelected);

  // il menu del tasto destro agisce sulla selezione: se si clicca fuori da
  // essa, diventa la riga cliccata (o nessuna)
  const beforeContextMenu = (event: MouseEvent) => {
    const target = event.target as Element;
    if (!areaRef.current?.contains(target)) {
      event.preventDefault(); // dal menu di una riga
      return;
    }
    const name = target.closest<HTMLElement>("[data-entry]")?.dataset.entry;
    if (!name) setSelected(new Set());
    else if (!selected.has(name)) setSelected(new Set([name]));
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
  const navigate = useNavigate();
  useEffect(() => {
    if (seenFinished.current !== finished) {
      seenFinished.current = finished;
      void revalidate();
    }
  }, [finished, revalidate]);

  const extract = async (archive: string, overwrite: boolean) => {
    setExtractError(null);
    try {
      const jobId = await startFileJob("extract", { path: archive, overwrite });
      if (!jobId) return;
      setArchiveJob({ jobId, title: `Estrazione di ${archive.split("/").at(-1)}`, archive });
      setArchiveJobOpen(true);
    } catch (reason) {
      setExtractError((reason as Error).message);
    }
  };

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
    extractError ??
    favoriteError ??
    deleteFetcher.data?.error ??
    pasteFetcher.data?.error ??
    null;
  const busyBulk = deleteFetcher.state !== "idle" || pasteFetcher.state !== "idle";

  const deleteFolders = deleteTargets?.filter((entry) => entry.type === "directory").length ?? 0;
  const inVolume = path.startsWith("/@volumes");

  /** Le azioni su una o più voci, uguali nel menu della riga e in quello del tasto destro. */
  const entryActions = (
    targets: FileEntry[],
    Item: typeof DropdownMenuItem | typeof ContextMenuItem,
    Separator: typeof DropdownMenuSeparator | typeof ContextMenuSeparator,
  ) => {
    const only = targets.length === 1 ? targets[0] : null;
    const target = only ? entryPath(path, only.name) : "";
    const locked = !canWrite || busyBulk;
    const folders = targets.filter((entry) => entry.type === "directory").map((entry) => entry.name);
    const starred: Favorite[] = targets.flatMap((entry) =>
      entry.type === "directory" || entry.type === "file"
        ? [{ path: entryPath(path, entry.name), name: entry.name.slice(0, 100), type: entry.type }]
        : [],
    );
    // di un collegamento contano i permessi di ciò a cui punta
    const permissionable = targets.flatMap((entry) =>
      entry.type === "directory" || entry.type === "file" ? [{ ...entry, type: entry.type }] : [],
    );
    const allStarred = starred.length > 0 && starred.every((item) => isFavorite(item.path));
    return (
      <>
        {only?.type === "directory" ? (
          <>
            <Item onSelect={() => void navigate(folderHref(target), { state: tabState })}>
              <FolderOpenIcon />
              Apri
            </Item>
            <Item onSelect={() => openTab(target)}>
              <PlusIcon />
              Apri in una nuova scheda
            </Item>
            <Separator />
          </>
        ) : null}
        {only?.type === "file" ? (
          <>
            {isArchive(only.name) ? null : (
              <Item onSelect={() => openFile({ path: target, name: only.name })}>
                <FileTextIcon />
                Apri
              </Item>
            )}
            <Item asChild>
              <a href={`/api/files/download?path=${encodeURIComponent(target)}`} download={only.name}>
                <DownloadIcon />
                Scarica
              </a>
            </Item>
            <Separator />
          </>
        ) : null}
        <Item disabled={locked} onSelect={() => stashClipboard("copy", targets)}>
          <CopyIcon />
          Copia
        </Item>
        <Item disabled={locked} onSelect={() => stashClipboard("cut", targets)}>
          <ScissorsIcon />
          Taglia
        </Item>
        {only ? (
          <Item disabled={locked} onSelect={() => setRenameTarget(only)}>
            <PencilIcon />
            Rinomina
          </Item>
        ) : null}
        {starred.length > 0 ? <Separator /> : null}
        {starred.length > 0 ? (
          <Item onSelect={() => void toggleFavorites(starred)}>
            {allStarred ? <StarOffIcon /> : <StarIcon />}
            {allStarred ? "Togli dai preferiti" : "Aggiungi ai preferiti"}
          </Item>
        ) : null}
        {folders.length > 0 ? (
          <Item onSelect={() => calculate(folders)}>
            <CalculatorIcon />
            Calcola dimensione
          </Item>
        ) : null}
        {inVolume ? null : (
          <>
            <Separator />
            {permissionable.length > 0 ? (
              <Item disabled={locked} onSelect={() => setPermissionTargets(permissionable)}>
                <KeyRoundIcon />
                Permessi…
              </Item>
            ) : null}
            {only?.type === "file" && isArchive(only.name) ? (
              <Item disabled={locked} onSelect={() => void extract(target, false)}>
                <PackageOpenIcon />
                Estrai qui
              </Item>
            ) : null}
            <Item disabled={locked} onSelect={() => setCompressing(targets.map((entry) => entry.name))}>
              <FolderArchiveIcon />
              Comprimi…
            </Item>
          </>
        )}
        <Separator />
        {trash ? (
          <Item disabled={locked} onSelect={() => askDelete(targets)}>
            <Trash2Icon />
            Sposta nel cestino
          </Item>
        ) : null}
        <Item variant="destructive" disabled={locked} onSelect={() => askDelete(targets, true)}>
          <Trash2Icon />
          Elimina definitivamente
        </Item>
      </>
    );
  };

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
        <Button
          variant="ghost"
          size="icon"
          className="size-8"
          title={isFavorite(path) ? "Togli dai preferiti" : "Aggiungi ai preferiti"}
          aria-pressed={isFavorite(path)}
          onClick={() =>
            void toggleFavorites([{ path, name: (segments.at(-1) ?? "/").slice(0, 100), type: "directory" }])
          }
        >
          <StarIcon className={cn(isFavorite(path) && "fill-amber-400 text-amber-500")} />
          <span className="sr-only">Cartella tra i preferiti</span>
        </Button>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <FileFavorites
            favorites={favorites}
            onOpen={(favorite) => {
              if (favorite.type === "directory") void navigate(folderHref(favorite.path), { state: tabState });
              else openFile({ path: favorite.path, name: favorite.path.split("/").at(-1)! });
            }}
            onSaved={() => void revalidate()}
          />
          {canWrite ? (
            <Button variant="outline" size="sm" asChild>
              <Link to="/files/trash">
                <Trash2Icon data-icon="inline-start" />
                Cestino
              </Link>
            </Button>
          ) : null}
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
          onClick={() => stashClipboard("copy", selectedEntries)}
        >
          <CopyIcon data-icon="inline-start" />
          Copia
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!canWrite || selected.size === 0 || busyBulk}
          onClick={() => stashClipboard("cut", selectedEntries)}
        >
          <ScissorsIcon data-icon="inline-start" />
          Taglia
        </Button>
        {inVolume ? null : (
          <Button
            variant="outline"
            size="sm"
            disabled={!canWrite || selected.size === 0 || busyBulk}
            onClick={() => setCompressing([...selected])}
          >
            <FolderArchiveIcon data-icon="inline-start" />
            Comprimi
          </Button>
        )}
        <Button
          variant="outline"
          size="sm"
          className="text-destructive"
          disabled={!canWrite || selected.size === 0 || busyBulk}
          onClick={() => askDelete(selectedEntries)}
        >
          <Trash2Icon data-icon="inline-start" />
          {deleteFetcher.state !== "idle" ? "Elimino…" : "Elimina"}
        </Button>
        {clipboard ? (
          <>
            <Button
              size="sm"
              disabled={!canWrite || busyBulk}
              onClick={paste}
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

      <ContextMenu>
        <ContextMenuTrigger asChild>
          <div
            ref={areaRef}
            className="relative flex flex-1 flex-col"
            onPointerDown={startMarquee}
            onContextMenu={beforeContextMenu}
            onDragStart={(event) => event.preventDefault()} // i nomi sono link: il browser trascinerebbe quelli
          >
            <div
              ref={boxRef}
              className="pointer-events-none absolute z-10 hidden rounded-sm border border-primary bg-primary/15"
            />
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
                      <TableHead className="hidden xl:table-cell">Proprietario</TableHead>
                      <TableHead className="hidden sm:table-cell">
                        Dimensione
                        {entries.some((entry) => entry.type === "directory") ? (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="ml-1 size-7 text-muted-foreground"
                            title="Calcola la dimensione di tutte le cartelle"
                            onClick={() =>
                              calculate(entries.filter((entry) => entry.type === "directory").map((entry) => entry.name))
                            }
                          >
                            <CalculatorIcon />
                            <span className="sr-only">Calcola la dimensione di tutte le cartelle</span>
                          </Button>
                        ) : null}
                      </TableHead>
                      <TableHead className="hidden lg:table-cell">Ultima modifica</TableHead>
                      <TableHead className="w-12" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {entries.map((entry) => (
                      <TableRow key={entry.name} data-entry={entry.name} data-state={selected.has(entry.name) ? "selected" : undefined}>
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
                              {isFavorite(entryPath(path, entry.name)) ? (
                                <StarIcon aria-label="tra i preferiti" className="size-3.5 fill-amber-400 text-amber-500" />
                              ) : null}
                            </Link>
                          ) : entry.type === "file" ? (
                            <button
                              type="button"
                              onClick={() => openFile({ path: entryPath(path, entry.name), name: entry.name })}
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
                              {isFavorite(entryPath(path, entry.name)) ? (
                                <StarIcon aria-label="tra i preferiti" className="size-3.5 fill-amber-400 text-amber-500" />
                              ) : null}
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
                        <TableCell className="hidden max-w-56 truncate text-muted-foreground xl:table-cell" title={entry.owner ? `${entry.owner}:${entry.group}` : undefined}>
                          {entry.owner ? `${entry.owner}:${entry.group}` : "—"}
                        </TableCell>
                        <TableCell className="hidden sm:table-cell">
                          {entry.type === "directory" ? (
                            <FolderSizeCell
                              size={sizes[entry.name]}
                              name={entry.name}
                              onCalculate={() => calculate([entry.name])}
                            />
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
                              <Button variant="ghost" size="icon" className="size-8" data-no-marquee>
                                <MoreHorizontalIcon />
                                <span className="sr-only">Azioni per {entry.name}</span>
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" className="min-w-52">
                              {entryActions([entry], DropdownMenuItem, DropdownMenuSeparator)}
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </div>
        </ContextMenuTrigger>
        <ContextMenuContent className="min-w-52">
          {selectedEntries.length > 0 ? (
            entryActions(selectedEntries, ContextMenuItem, ContextMenuSeparator)
          ) : (
            <>
              <ContextMenuItem disabled={!canWrite} onSelect={() => setNewFolderOpen(true)}>
                <FolderPlusIcon />
                Nuova cartella
              </ContextMenuItem>
              <ContextMenuItem disabled={!canWrite} onSelect={() => fileInputRef.current?.click()}>
                <UploadIcon />
                Carica file
              </ContextMenuItem>
              <ContextMenuItem disabled={!canWrite} onSelect={() => folderInputRef.current?.click()}>
                <FolderUpIcon />
                Carica una cartella
              </ContextMenuItem>
              <ContextMenuSeparator />
              <ContextMenuItem disabled={!canWrite || !clipboard || busyBulk} onSelect={paste}>
                <ClipboardPasteIcon />
                {clipboard ? `Incolla ${clipboard.sources.length}` : "Incolla"}
              </ContextMenuItem>
              <ContextMenuItem
                disabled={entries.length === 0}
                onSelect={() => setSelected(new Set(entries.map((entry) => entry.name)))}
              >
                <SquareDashedMousePointerIcon />
                Seleziona tutto
              </ContextMenuItem>
              <ContextMenuSeparator />
              <ContextMenuItem onSelect={() => void revalidate()}>
                <RefreshCwIcon />
                Aggiorna
              </ContextMenuItem>
            </>
          )}
        </ContextMenuContent>
      </ContextMenu>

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

      <AlertDialog
        open={extractConflict !== null}
        onOpenChange={(open) => {
          if (!open) setExtractConflict(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {extractConflict?.count === 1
                ? "Un file esiste già"
                : `${extractConflict?.count.toLocaleString("it-IT") ?? 0} file esistono già`}
            </AlertDialogTitle>
            <AlertDialogDescription className="break-words">
              {extractConflict?.names.join(", ")}
              {extractConflict && extractConflict.count > extractConflict.names.length ? "…" : ""}. I file
              con lo stesso nome vengono sostituiti con quelli dell'archivio. Gli altri restano.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (extractConflict) void extract(extractConflict.archive, true);
              }}
            >
              Sostituisci
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <FilePermissionsDialog
        path={path}
        targets={permissionTargets}
        isAdmin={role === "admin"}
        onClose={() => setPermissionTargets(null)}
        onDone={() => void revalidate()}
      />

      <FileCompressDialog
        path={path}
        names={compressing}
        onClose={() => setCompressing(null)}
        onStarted={(jobId, archive) => {
          setCompressing(null);
          setArchiveJob({ jobId, title: `Creazione di ${archive}` });
          setArchiveJobOpen(true);
        }}
      />

      <JobLogDialog<FileJob>
        open={archiveJobOpen}
        onOpenChange={(open) => {
          setArchiveJobOpen(open);
          if (!open) void revalidate(); // chiusa prima della fine: mostra almeno ciò che c'è
        }}
        jobId={archiveJob?.jobId ?? null}
        title={archiveJob?.title ?? ""}
        pollPath="/api/files/job"
        onSettled={(job) => {
          void revalidate();
          if (job.conflictCount > 0 && archiveJob?.archive) {
            setArchiveJobOpen(false);
            setExtractConflict({ archive: archiveJob.archive, names: job.conflicts, count: job.conflictCount });
          }
        }}
      />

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
        open={deleteTargets !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTargets(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">
              {deletePermanent ? "Eliminare definitivamente" : "Spostare nel cestino"}{" "}
              {deleteTargets?.length === 1 ? deleteTargets[0]!.name : `${deleteTargets?.length ?? 0} elementi`}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {!deletePermanent
                ? "Potrai ripristinare tutto dalla pagina Cestino. Nel frattempo continua a occupare spazio."
                : trash
                  ? "L'operazione non può essere annullata."
                  : "Per questa cartella il cestino non è disponibile. L'operazione non può essere annullata."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deletePermanent && deleteFolders > 0 ? (
            <Label className="flex items-start gap-2 rounded-lg border border-destructive/50 bg-destructive/10 p-3 text-sm font-normal text-destructive">
              <Checkbox
                className="border-destructive bg-background"
                checked={deleteConfirmed}
                onCheckedChange={(checked) => setDeleteConfirmed(checked === true)}
              />
              {deleteFolders === 1
                ? "Elimina la cartella con tutto quello che contiene"
                : `Elimina ${deleteFolders} cartelle con tutto quello che contengono`}
            </Label>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant={deletePermanent ? "destructive" : "default"}
              disabled={deletePermanent && deleteFolders > 0 && !deleteConfirmed}
              onClick={() => {
                const targets: DeleteTarget[] = (deleteTargets ?? []).map((entry) => ({
                  path: entryPath(path, entry.name),
                  recursive: entry.type === "directory",
                }));
                void deleteFetcher.submit(
                  { intent: "delete", permanent: String(deletePermanent), targets: JSON.stringify(targets) },
                  { method: "post" },
                );
              }}
            >
              {deletePermanent ? "Elimina definitivamente" : "Sposta nel cestino"}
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
