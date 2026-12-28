import { useSyncExternalStore } from "react";
import { apiFetch } from "~/lib/api";

/* I caricamenti vivono fuori dai componenti: continuano mentre si cambia
 * pagina. Ogni file parte a blocchi, quindi non c'è un limite di dimensione e
 * se cade la rete si riprende dall'ultimo blocco. */

/** Il server ne accetta al massimo 5 MiB; nei volumi Docker serve un multiplo di 1 MiB. */
const BLOCK_BYTES = 4 * 1024 * 1024;
const PARALLEL_FILES = 3;
/** Attese tra i tentativi: circa due minuti, abbastanza per un riavvio di Nyra. */
const RETRY_SECONDS = [1, 2, 5, 10, 15, 30, 30, 30];
/** Senza progressi per questo tempo la connessione è considerata persa. */
const STALL_MS = 90_000;
const REFRESH_MS = 250;

export type PickedFile = { file: File; folder: string[] };
export type Picked = { files: PickedFile[]; emptyFolders: string[][] };

type Job = {
  id: string;
  path: string;
  folder: string[];
  /** null: solo una cartella vuota. */
  file: File | null;
  offset: number;
  /** Byte del blocco in viaggio. */
  sending: number;
  retrying: boolean;
};

export type UploadFailure = { id: string; name: string; error: string };

export type UploadState = {
  running: boolean;
  total: number;
  done: number;
  totalBytes: number;
  sentBytes: number;
  bytesPerSecond: number;
  active: { id: string; name: string; size: number; sent: number; retrying: boolean }[];
  failures: UploadFailure[];
  failed: number;
  /** Aumenta ogni volta che la coda si svuota. */
  finished: number;
};

const EMPTY: UploadState = {
  running: false, total: 0, done: 0, totalBytes: 0, sentBytes: 0, bytesPerSecond: 0,
  active: [], failures: [], failed: 0, finished: 0,
};
const SHOWN_FAILURES = 50;

let queue: Job[] = [];
let next = 0;
let active = new Set<Job>();
let failures: { job: Job; error: string }[] = [];
let total = 0;
let done = 0;
let totalBytes = 0;
let doneBytes = 0;
let finished = 0;
let abort = new AbortController();
let samples: { at: number; bytes: number }[] = [];
let state = EMPTY;
let timer: ReturnType<typeof setTimeout> | null = null;
const listeners = new Set<() => void>();

const sizeOf = (job: Job) => job.file?.size ?? 0;
const nameOf = (job: Job) => [...job.folder, ...(job.file ? [job.file.name] : [])].join("/");

function publish() {
  timer = null;
  let sentBytes = doneBytes;
  for (const job of active) sentBytes += job.offset + job.sending;
  const now = Date.now();
  samples = [...samples.filter((sample) => now - sample.at < 5000), { at: now, bytes: sentBytes }];
  const oldest = samples[0]!;
  const elapsed = now - oldest.at;
  state = {
    running: active.size > 0,
    total,
    done,
    totalBytes,
    sentBytes,
    bytesPerSecond: elapsed > 500 ? Math.max(0, ((sentBytes - oldest.bytes) * 1000) / elapsed) : state.bytesPerSecond,
    active: [...active].map((job) => ({
      id: job.id,
      name: nameOf(job),
      size: sizeOf(job),
      sent: job.offset + job.sending,
      retrying: job.retrying,
    })),
    failures: failures.slice(0, SHOWN_FAILURES).map(({ job, error }) => ({ id: job.id, name: nameOf(job), error })),
    failed: failures.length,
    finished,
  };
  for (const listener of listeners) listener();
}

/** Con migliaia di file piccoli la pagina si aggiorna comunque poche volte al secondo. */
function changed() {
  timer ??= setTimeout(publish, REFRESH_MS);
}

function warnBeforeLeaving(event: BeforeUnloadEvent) {
  event.preventDefault();
}

function url(job: Job, extra: Record<string, string> = {}): string {
  const query = new URLSearchParams({ path: job.path, id: job.id, ...extra });
  if (job.folder.length > 0) query.set("folder", job.folder.join("/"));
  return `/api/files/upload?${query}`;
}

class Refused extends Error {}

/** XMLHttpRequest perché fetch non dice quanto è già partito. */
function sendBlock(job: Job, body: ArrayBuffer, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    let stalled = setTimeout(() => request.abort(), STALL_MS);
    const cancel = () => request.abort();
    signal.addEventListener("abort", cancel);
    request.upload.onprogress = (event) => {
      clearTimeout(stalled);
      stalled = setTimeout(() => request.abort(), STALL_MS);
      job.sending = Math.min(event.loaded, body.byteLength);
      changed();
    };
    request.onloadend = () => {
      clearTimeout(stalled);
      signal.removeEventListener("abort", cancel);
      if (request.status === 200) {
        resolve();
        return;
      }
      let message: string | undefined;
      try {
        message = (JSON.parse(request.responseText) as { error?: string }).error;
      } catch {
        /* risposta di un proxy, o nessuna risposta */
      }
      if (request.status === 401) message = "sessione scaduta: accedi di nuovo e riprova";
      message ??= request.status === 0 ? "server non raggiungibile" : `HTTP ${request.status}`;
      // 408 e 429 e i 5xx passano da soli, un rifiuto no
      const refused = request.status >= 400 && request.status < 500 && request.status !== 408 && request.status !== 429;
      reject(refused ? new Refused(message) : new Error(message));
    };
    request.open(
      "PUT",
      url(job, {
        ...(job.file ? { name: job.file.name } : {}),
        offset: String(job.offset),
        size: String(sizeOf(job)),
      }),
    );
    request.setRequestHeader("content-type", "application/octet-stream");
    request.send(body);
  });
}

function pause(seconds: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const wait = setTimeout(resolve, seconds * 1000);
    signal.addEventListener("abort", () => { clearTimeout(wait); resolve(); }, { once: true });
  });
}

async function uploadJob(job: Job, signal: AbortSignal): Promise<void> {
  const size = sizeOf(job);
  let attempts = 0;
  do {
    let body = new ArrayBuffer(0);
    if (job.file) {
      try {
        body = await job.file.slice(job.offset, job.offset + BLOCK_BYTES).arrayBuffer();
      } catch {
        throw new Refused("il file sul tuo computer è stato modificato o non è più leggibile");
      }
    }
    if (signal.aborted) return;
    try {
      await sendBlock(job, body, signal);
      job.offset += body.byteLength;
      attempts = 0;
      job.retrying = false;
    } catch (error) {
      if (signal.aborted) return;
      if (error instanceof Refused || attempts >= RETRY_SECONDS.length) throw error;
      job.retrying = true;
      job.sending = 0;
      changed();
      await pause(RETRY_SECONDS[attempts++]!, signal);
      if (signal.aborted) return;
      continue;
    } finally {
      job.sending = 0;
    }
    changed();
  } while (job.offset < size || job.retrying);
}

async function worker(signal: AbortSignal) {
  while (!signal.aborted && next < queue.length) {
    const job = queue[next]!;
    next += 1;
    active.add(job);
    changed();
    try {
      await uploadJob(job, signal);
      if (signal.aborted) return;
      done += 1;
      doneBytes += sizeOf(job);
    } catch (error) {
      if (signal.aborted) return;
      // dopo un rifiuto si ricomincia da capo, dopo un problema di rete si riprende
      if (error instanceof Refused) job.offset = 0;
      failures.push({ job, error: error instanceof Error ? error.message : String(error) });
    }
    active.delete(job);
  }
  if (!signal.aborted && active.size === 0) {
    queue = [];
    next = 0;
    finished += 1;
    window.removeEventListener("beforeunload", warnBeforeLeaving);
    changed();
  }
}

function enqueue(jobs: Job[]) {
  if (jobs.length === 0) return;
  if (active.size === 0) {
    samples = [];
    window.addEventListener("beforeunload", warnBeforeLeaving);
  }
  // non con push(...jobs): con centinaia di migliaia di file supera lo stack
  queue = queue.concat(jobs);
  const free = Math.min(PARALLEL_FILES - active.size, jobs.length);
  for (let i = 0; i < free; i += 1) void worker(abort.signal);
  changed();
}

export function startUpload(path: string, picked: Picked) {
  if (active.size === 0 && failures.length === 0) {
    total = done = totalBytes = doneBytes = 0;
  }
  const job = (folder: string[], file: File | null): Job => ({
    id: Array.from(crypto.getRandomValues(new Uint8Array(12)), (byte) => byte.toString(16).padStart(2, "0")).join(""),
    path, folder, file, offset: 0, sending: 0, retrying: false,
  });
  const jobs = [
    ...picked.emptyFolders.map((folder) => job(folder, null)),
    ...picked.files.map(({ folder, file }) => job(folder, file)),
  ];
  total += jobs.length;
  for (const item of jobs) totalBytes += sizeOf(item);
  enqueue(jobs);
}

export function retryFailedUploads() {
  const jobs = failures.map(({ job }) => job);
  failures = [];
  enqueue(jobs);
}

/** Ferma tutto e toglie dal server i file a metà; quelli già completi restano. */
export function cancelUploads() {
  const partial = [...active, ...failures.map(({ job }) => job)].filter((job) => job.offset > 0 || active.has(job));
  abort.abort();
  abort = new AbortController();
  window.removeEventListener("beforeunload", warnBeforeLeaving);
  // con calma: l'agent potrebbe stare ancora scrivendo l'ultimo blocco
  setTimeout(() => {
    for (const job of partial) {
      if (job.file) void apiFetch(url(job), { method: "DELETE" }).catch(() => undefined);
    }
  }, 1000);
  queue = [];
  next = 0;
  active = new Set();
  failures = [];
  total = done = totalBytes = doneBytes = 0;
  finished += 1;
  publish();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export const useUploads = () => useSyncExternalStore(subscribe, () => state, () => EMPTY);

// ------------------------------------------------ file scelti o trascinati

const readFile = (entry: FileSystemFileEntry) =>
  new Promise<File>((resolve, reject) => entry.file(resolve, reject));

/** Il browser restituisce le voci di una cartella a gruppi di 100. */
async function readFolder(entry: FileSystemDirectoryEntry): Promise<FileSystemEntry[]> {
  const reader = entry.createReader();
  const entries: FileSystemEntry[] = [];
  for (;;) {
    const group = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));
    if (group.length === 0) return entries;
    entries.push(...group);
  }
}

/** Va chiamata dentro l'evento drop: dopo, il browser svuota l'elenco. */
export function readDrop(data: DataTransfer): Promise<Picked> {
  const entries = Array.from(data.items)
    .filter((item) => item.kind === "file")
    .map((item) => item.webkitGetAsEntry())
    .filter((entry) => entry !== null);
  const picked: Picked = { files: [], emptyFolders: [] };
  const visit = async (entry: FileSystemEntry, folder: string[]) => {
    if (entry.isFile) {
      picked.files.push({ file: await readFile(entry as FileSystemFileEntry), folder });
      return;
    }
    const inside = [...folder, entry.name];
    const children = await readFolder(entry as FileSystemDirectoryEntry);
    if (children.length === 0) picked.emptyFolders.push(inside);
    for (const child of children) await visit(child, inside);
  };
  return (async () => {
    for (const entry of entries) await visit(entry, []);
    return picked;
  })();
}

/** Con la scelta di una cartella ogni file porta il suo percorso relativo. */
export function readInput(files: FileList): Picked {
  return {
    files: Array.from(files, (file) => ({ file, folder: file.webkitRelativePath.split("/").slice(0, -1) })),
    emptyFolders: [],
  };
}

/** I nomi che compariranno nella cartella di destinazione. */
export function topLevelNames({ files, emptyFolders }: Picked): Set<string> {
  const names = new Set<string>();
  for (const { file, folder } of files) names.add(folder[0] ?? file.name);
  for (const [name] of emptyFolders) if (name) names.add(name);
  return names;
}
