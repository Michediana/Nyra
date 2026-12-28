import { useEffect, useMemo, useRef, useState } from "react";
import { useFetcher } from "react-router";
import Editor from "@monaco-editor/react";
import { FileIcon, FolderIcon, ImageIcon, Loader2Icon, SaveIcon } from "lucide-react";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "~/components/ui/accordion";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "~/components/ui/dialog";
import { Sidebar, SidebarContent, SidebarHeader, SidebarProvider } from "~/components/ui/sidebar";
import { useIsDark } from "~/lib/theme";
import type { clientAction as contentAction } from "~/routes/files.content";
import type { clientLoader as filesLoader } from "~/routes/files";

// Deve combaciare con MAX_FS_FILE_BYTES di @nyra/protocol: di più non si potrebbe salvare.
const MAX_EDIT_BYTES = 5 * 1024 * 1024;

export type WorkbenchFile = { path: string; name: string };

const IMAGE_EXTENSIONS = new Set([
  "png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "ico", "avif", "tiff", "tif",
]);

/** Le immagini vengono mostrate; tutto il resto viene aperto come testo in
 * Monaco, che riconosce il linguaggio dall'estensione. */
export function fileKind(name: string): "image" | "text" {
  const ext = name.split(".").at(-1)?.toLowerCase() ?? "";
  return IMAGE_EXTENSIONS.has(ext) ? "image" : "text";
}

function downloadUrl(path: string): string {
  return `/api/files/download?path=${encodeURIComponent(path)}`;
}

function entryPath(dir: string, name: string): string {
  return dir === "/" ? `/${name}` : `${dir}/${name}`;
}

/** La directory che contiene il file: "/a/b/c.txt" → "/a/b", "/c.txt" → "/". */
function parentDir(filePath: string): string {
  const separator = filePath.lastIndexOf("/");
  return separator <= 0 ? "/" : filePath.slice(0, separator);
}

function TreeFile({
  name,
  path,
  isActive,
  onOpenFile,
}: {
  name: string;
  path: string;
  isActive: boolean;
  onOpenFile: (file: WorkbenchFile) => void;
}) {
  const buttonRef = useRef<HTMLButtonElement>(null);

  // Scrolla in vista solo quando il file DIVENTA attivo (apertura iniziale),
  // mai sui semplici re-render: una callback ref inline si riaggancerebbe a
  // ogni cambio di stato dei fetcher dell'albero, riportando lo scroll della
  // sidebar sul file attivo mentre l'utente sta esplorando altre cartelle.
  useEffect(() => {
    if (isActive) {
      buttonRef.current?.scrollIntoView({ block: "nearest" });
    }
  }, [isActive]);

  return (
    <button
      ref={buttonRef}
      type="button"
      onClick={() => onOpenFile({ path, name })}
      className={`flex w-full items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-sidebar-accent hover:text-sidebar-accent-foreground ${
        isActive ? "bg-sidebar-accent font-medium text-sidebar-accent-foreground" : ""
      }`}
    >
      {fileKind(name) === "image" ? (
        <ImageIcon className="size-3.5 shrink-0 text-muted-foreground" />
      ) : (
        <FileIcon className="size-3.5 shrink-0 text-muted-foreground" />
      )}
      <span className="truncate">{name}</span>
    </button>
  );
}

function TreeFolder({
  path,
  name,
  defaultExpanded,
  activePath,
  onOpenFile,
}: {
  path: string;
  name: string;
  /** Path da aprire (e caricare) subito: la catena di antenati del file attivo. */
  defaultExpanded: ReadonlySet<string>;
  activePath: string | null;
  onOpenFile: (file: WorkbenchFile) => void;
}) {
  const fetcher = useFetcher<typeof filesLoader>();
  const autoLoad = defaultExpanded.has(path);
  const load = () => {
    if (fetcher.state === "idle" && fetcher.data === undefined) {
      fetcher.load(`/files?path=${encodeURIComponent(path)}`);
    }
  };

  useEffect(() => {
    if (autoLoad) load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoLoad]);

  const entries = fetcher.data?.entries ?? [];
  const folders = entries.filter((entry) => entry.type === "directory");
  const files = entries.filter((entry) => entry.type === "file");

  const body =
    fetcher.data === undefined ? (
      <div className="flex items-center gap-2 py-1 pl-2 text-xs text-muted-foreground">
        <Loader2Icon className="size-3 animate-spin" />
        Caricamento…
      </div>
    ) : fetcher.data.error ? (
      <p className="py-1 pl-2 text-xs text-destructive">{fetcher.data.error}</p>
    ) : entries.length === 0 ? (
      <p className="py-1 pl-2 text-xs text-muted-foreground">Cartella vuota</p>
    ) : (
      <>
        {folders.length > 0 ? (
          <Accordion
            type="multiple"
            defaultValue={folders
              .map((folder) => entryPath(path, folder.name))
              .filter((folderPath) => defaultExpanded.has(folderPath))}
          >
            {folders.map((folder) => (
              <TreeFolder
                key={folder.name}
                path={entryPath(path, folder.name)}
                name={folder.name}
                defaultExpanded={defaultExpanded}
                activePath={activePath}
                onOpenFile={onOpenFile}
              />
            ))}
          </Accordion>
        ) : null}
        {files.map((file) => (
          <TreeFile
            key={file.name}
            name={file.name}
            path={entryPath(path, file.name)}
            isActive={activePath === entryPath(path, file.name)}
            onOpenFile={onOpenFile}
          />
        ))}
      </>
    );

  return (
    <AccordionItem value={path} className="border-none">
      <AccordionTrigger className="py-1 pr-1 hover:no-underline" onClick={load}>
        <span className="flex min-w-0 items-center gap-2 text-sm">
          <FolderIcon className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate">{name}</span>
        </span>
      </AccordionTrigger>
      {/* h-auto: l'altezza di default è bloccata alla misura fatta all'apertura
          (var --radix-accordion-content-height), ma qui il contenuto arriva
          dopo, in modo asincrono, e verrebbe tagliato dall'overflow-hidden */}
      <AccordionContent className="h-auto pb-0 pl-4">{body}</AccordionContent>
    </AccordionItem>
  );
}

function TextEditorPane({
  file,
  canWrite,
}: {
  file: WorkbenchFile;
  canWrite: boolean;
}) {
  const [status, setStatus] = useState<"loading" | "error" | "ready">("loading");
  const [initialText, setInitialText] = useState("");
  const [loadError, setLoadError] = useState<string | null>(null);
  const [dirty, setDirty] = useState(false);
  const latestText = useRef("");
  const saveFetcher = useFetcher<typeof contentAction>();

  useEffect(() => {
    let cancelled = false;
    setStatus("loading");
    setDirty(false);
    (async () => {
      const response = await fetch(downloadUrl(file.path));
      if (cancelled) return;
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        setLoadError(body?.error ?? `impossibile aprire il file (HTTP ${response.status})`);
        setStatus("error");
        return;
      }
      if (Number(response.headers.get("content-length")) > MAX_EDIT_BYTES) {
        void response.body?.cancel();
        setLoadError("Il file è troppo grande per l'editor (massimo 5 MB). Puoi scaricarlo dall'elenco.");
        setStatus("error");
        return;
      }
      const text = await response.text();
      if (cancelled) return;
      latestText.current = text;
      setInitialText(text);
      setStatus("ready");
    })().catch((error) => {
      if (!cancelled) {
        setLoadError(error instanceof Error ? error.message : String(error));
        setStatus("error");
      }
    });
    return () => {
      cancelled = true;
    };
  }, [file.path]);

  const saving = saveFetcher.state !== "idle";
  useEffect(() => {
    if (saveFetcher.state === "idle" && saveFetcher.data?.ok) {
      setDirty(false);
    }
  }, [saveFetcher.state, saveFetcher.data]);

  const isDark = useIsDark();

  if (status === "loading") {
    return (
      <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
        <Loader2Icon className="size-4 animate-spin" />
        Caricamento di {file.name}…
      </div>
    );
  }
  if (status === "error") {
    return (
      <div className="flex flex-1 items-center justify-center p-6 text-sm text-destructive">
        {loadError}
      </div>
    );
  }

  return (
    <>
      {/* pr-12: spazio per la X del dialog */}
      <div className="flex items-center gap-2 border-b py-2 pr-12 pl-4">
        <span className="truncate font-mono text-sm">{file.path}</span>
        {dirty ? <Badge variant="outline">modificato</Badge> : null}
        {saveFetcher.data?.error ? (
          <span className="truncate text-xs text-destructive">{saveFetcher.data.error}</span>
        ) : saveFetcher.data?.ok && !dirty ? (
          <span className="text-xs text-muted-foreground">salvato</span>
        ) : null}
        <Button
          size="sm"
          className="ml-auto"
          disabled={!canWrite || saving || !dirty}
          onClick={() => {
            saveFetcher.submit(
              { path: file.path, content: latestText.current },
              { method: "post", action: "/files/content" },
            );
          }}
        >
          <SaveIcon data-icon="inline-start" />
          {saving ? "Salvataggio…" : "Salva"}
        </Button>
      </div>
      <div className="min-h-0 flex-1">
        <Editor
          key={file.path}
          path={file.path}
          defaultValue={initialText}
          theme={isDark ? "vs-dark" : "light"}
          onChange={(value) => {
            latestText.current = value ?? "";
            setDirty(true);
          }}
          options={{
            readOnly: !canWrite,
            minimap: { enabled: false },
            automaticLayout: true,
            scrollBeyondLastLine: false,
          }}
        />
      </div>
    </>
  );
}

function ImagePane({ file }: { file: WorkbenchFile }) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [file.path]);

  return (
    <>
      {/* pr-12: spazio per la X del dialog */}
      <div className="flex items-center gap-2 border-b py-2 pr-12 pl-4">
        <span className="truncate font-mono text-sm">{file.path}</span>
        <Badge variant="outline">immagine</Badge>
      </div>
      <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4">
        {failed ? (
          <p className="text-sm text-destructive">
            Impossibile caricare l'immagine (formato non supportato o file non leggibile).
          </p>
        ) : (
          <img
            src={downloadUrl(file.path)}
            alt={file.name}
            className="max-h-full max-w-full object-contain"
            onError={() => setFailed(true)}
          />
        )}
      </div>
    </>
  );
}

export function FileWorkbench({
  open,
  onOpenChange,
  initialFile,
  canWrite,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialFile: WorkbenchFile | null;
  canWrite: boolean;
}) {
  const [activeFile, setActiveFile] = useState<WorkbenchFile | null>(null);
  const [monacoReady, setMonacoReady] = useState(false);

  // L'albero è radicato nella cartella del file aperto: mostrare tutto il
  // filesystem dalla root sarebbe rumore. Le sottocartelle restano navigabili.
  const treeRoot = useMemo(
    () => (initialFile ? parentDir(initialFile.path) : "/"),
    [initialFile],
  );
  const defaultExpanded = useMemo(() => new Set([treeRoot]), [treeRoot]);

  useEffect(() => {
    if (open) {
      setActiveFile(initialFile);
    }
  }, [open, initialFile]);

  useEffect(() => {
    if (!open || monacoReady) return;
    import("~/lib/monaco-setup").then(() => setMonacoReady(true));
  }, [open, monacoReady]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="h-[94vh] w-[96vw] max-w-[96vw] overflow-hidden p-0 sm:max-w-[96vw]">
        <DialogTitle className="sr-only">Editor file</DialogTitle>
        <DialogDescription className="sr-only">
          Sfoglia l'albero dei file a sinistra e modifica o visualizza il file a destra.
        </DialogDescription>
        <SidebarProvider className="min-h-full min-w-0 items-start">
          <Sidebar collapsible="none" className="hidden h-full w-72 shrink-0 border-r md:flex">
            <SidebarHeader
              className="truncate border-b px-3 py-2 font-mono text-sm font-medium"
              title={treeRoot}
            >
              {treeRoot}
            </SidebarHeader>
            <SidebarContent className="p-2">
              <Accordion key={treeRoot} type="multiple" defaultValue={[treeRoot]}>
                <TreeFolder
                  path={treeRoot}
                  name={treeRoot === "/" ? "/" : (treeRoot.split("/").at(-1) ?? treeRoot)}
                  defaultExpanded={defaultExpanded}
                  activePath={activeFile?.path ?? null}
                  onOpenFile={setActiveFile}
                />
              </Accordion>
            </SidebarContent>
          </Sidebar>
          <main className="flex h-full min-w-0 flex-1 flex-col">
            {activeFile === null ? (
              <div className="flex flex-1 items-center justify-center text-sm text-muted-foreground">
                Seleziona un file dall'albero per aprirlo.
              </div>
            ) : fileKind(activeFile.name) === "image" ? (
              <ImagePane file={activeFile} />
            ) : monacoReady ? (
              <TextEditorPane file={activeFile} canWrite={canWrite} />
            ) : (
              <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
                <Loader2Icon className="size-4 animate-spin" />
                Caricamento dell'editor…
              </div>
            )}
          </main>
        </SidebarProvider>
      </DialogContent>
    </Dialog>
  );
}
