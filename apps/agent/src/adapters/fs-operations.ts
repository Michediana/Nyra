import { promises as fs } from "node:fs";
import type { Dirent, Stats } from "node:fs";
import { dirname, join, resolve, sep } from "node:path";
import {
  MAX_FS_FILE_BYTES,
  type FsCopyOperation,
  type FsDeleteOperation,
  type FsListOperation,
  type FsListResult,
  type FsMkdirOperation,
  type FsMoveOperation,
  type FsReadOperation,
  type FsReadResult,
  type FsRenameOperation,
  type FsWriteOperation,
} from "@nyra/protocol";
import type { AdapterOutcome, AgentAdapter } from "./agent-adapter.js";
import {
  deleteVolumeEntry,
  listVolumeDirectory,
  listVolumesAsEntries,
  makeVolumeDirectory,
  parseVolumePath,
  readVolumeFile,
  renameVolumeEntry,
  transferVolumeEntry,
  writeVolumeFile,
} from "../docker-volume-fs.js";

/** Root reale sotto cui vive tutto il filesystem visibile dal file manager.
 * I path del protocollo sono virtuali (POSIX, assoluti) e vengono risolti qui. */
const FS_ROOT = resolve(
  process.env.NYRA_FS_ROOT ?? (process.platform === "win32" ? "C:\\" : "/"),
);

/** Lo schema FsPath ha già rifiutato "..", backslash e byte nulli; questa è
 * difesa in profondità nel processo privilegiato: dopo la join il path reale
 * deve ancora stare sotto FS_ROOT. */
function toRealPath(virtualPath: string): string {
  const segments = virtualPath.split("/").filter(Boolean);
  const real = join(FS_ROOT, ...segments);
  const rootWithSep = FS_ROOT.endsWith(sep) ? FS_ROOT : FS_ROOT + sep;
  if (real !== FS_ROOT && !real.startsWith(rootWithSep)) {
    throw new Error("path escapes the configured filesystem root");
  }
  return real;
}

function describeFsError(error: unknown): string {
  const code = (error as NodeJS.ErrnoException)?.code;
  switch (code) {
    case "ENOENT":
      return "file or directory not found";
    case "EACCES":
    case "EPERM":
      return "permission denied";
    case "EEXIST":
      return "an entry with that name already exists";
    case "ENOTEMPTY":
      return "directory is not empty";
    case "EISDIR":
      return "target is a directory";
    case "ENOTDIR":
      return "target is not a directory";
    case "EBUSY":
      return "file is in use";
    default:
      return error instanceof Error ? error.message : String(error);
  }
}

function entryType(entry: Dirent | Stats): "directory" | "file" | "symlink" | "other" {
  if (entry.isDirectory()) return "directory";
  if (entry.isFile()) return "file";
  if (entry.isSymbolicLink()) return "symlink";
  return "other";
}

/** Rende il mode in stile `ls -l` (drwxr-xr-x). Su Windows i bit sono quelli
 * sintetizzati da Node (lettura/scrittura), comunque utili come indicazione. */
function formatPermissions(stats: Stats, type: string): string {
  const typeChar =
    type === "directory" ? "d" : type === "symlink" ? "l" : "-";
  const mode = stats.mode;
  let out = typeChar;
  for (const shift of [6, 3, 0]) {
    const bits = (mode >> shift) & 0b111;
    out += bits & 0b100 ? "r" : "-";
    out += bits & 0b010 ? "w" : "-";
    out += bits & 0b001 ? "x" : "-";
  }
  return out;
}

async function listDirectory(
  operation: FsListOperation,
): Promise<AdapterOutcome<FsListResult>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") return listVolumesAsEntries();
  if (volumePath) return listVolumeDirectory(volumePath);
  try {
    const realPath = toRealPath(operation.payload.path);
    const dirents = await fs.readdir(realPath, { withFileTypes: true });
    const entries: FsListResult["entries"] = [];

    for (const dirent of dirents) {
      // lstat separato per size/mtime: se fallisce (entry sparita, permessi)
      // l'entry resta visibile con metadati vuoti invece di rompere il listing.
      let stats: Stats | null = null;
      try {
        stats = await fs.lstat(join(realPath, dirent.name));
      } catch {
        stats = null;
      }
      const type = entryType(stats ?? dirent);
      entries.push({
        name: dirent.name,
        type,
        size: type === "file" && stats ? stats.size : null,
        modifiedAt: stats ? stats.mtime.toISOString() : "",
        permissions: stats ? formatPermissions(stats, type) : "",
      });
    }

    entries.sort((a, b) => {
      if (a.type === "directory" && b.type !== "directory") return -1;
      if (a.type !== "directory" && b.type === "directory") return 1;
      return a.name.localeCompare(b.name);
    });

    return { ok: true, result: { entries } };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function makeDirectory(operation: FsMkdirOperation): Promise<AdapterOutcome<null>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") {
    return { ok: false, error: "create volumes from the volumes page" };
  }
  if (volumePath) return makeVolumeDirectory(volumePath, operation.payload.name);
  try {
    const realPath = join(toRealPath(operation.payload.path), operation.payload.name);
    await fs.mkdir(realPath);
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function renameEntry(operation: FsRenameOperation): Promise<AdapterOutcome<null>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") {
    return { ok: false, error: "cannot rename the volumes root" };
  }
  if (volumePath) return renameVolumeEntry(volumePath, operation.payload.newName);
  try {
    const realPath = toRealPath(operation.payload.path);
    const target = join(dirname(realPath), operation.payload.newName);
    // rename POSIX sovrascrive silenziosamente il target: verifica esplicita.
    try {
      await fs.lstat(target);
      return { ok: false, error: "an entry with that name already exists" };
    } catch {
      // il target non esiste: ok
    }
    await fs.rename(realPath, target);
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function deleteEntry(operation: FsDeleteOperation): Promise<AdapterOutcome<null>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") {
    return { ok: false, error: "cannot delete the volumes root" };
  }
  if (volumePath) return deleteVolumeEntry(volumePath);
  try {
    const realPath = toRealPath(operation.payload.path);
    if (realPath === FS_ROOT) {
      return { ok: false, error: "cannot delete the filesystem root" };
    }
    const stats = await fs.lstat(realPath);
    if (stats.isDirectory()) {
      // Niente rm ricorsivo: cancellare un albero intero da un pannello web
      // merita una conferma dedicata, non un default silenzioso.
      await fs.rmdir(realPath);
    } else {
      await fs.unlink(realPath);
    }
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function readFileContent(
  operation: FsReadOperation,
): Promise<AdapterOutcome<FsReadResult>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") {
    return { ok: false, error: "target is not a regular file" };
  }
  if (volumePath) return readVolumeFile(volumePath);
  try {
    const realPath = toRealPath(operation.payload.path);
    const stats = await fs.lstat(realPath);
    if (!stats.isFile()) {
      return { ok: false, error: "target is not a regular file" };
    }
    if (stats.size > MAX_FS_FILE_BYTES) {
      return {
        ok: false,
        error: `file is larger than ${MAX_FS_FILE_BYTES} bytes (streaming not supported yet)`,
      };
    }
    const content = await fs.readFile(realPath);
    const name = operation.payload.path.split("/").at(-1) ?? "download";
    return { ok: true, result: { name, contentBase64: content.toString("base64") } };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function writeFileContent(operation: FsWriteOperation): Promise<AdapterOutcome<null>> {
  const volumePath = parseVolumePath(operation.payload.path);
  if (volumePath === "volumes-root") {
    return { ok: false, error: "cannot upload into the volumes root" };
  }
  try {
    const content = Buffer.from(operation.payload.contentBase64, "base64");
    if (content.length > MAX_FS_FILE_BYTES) {
      return { ok: false, error: `file is larger than ${MAX_FS_FILE_BYTES} bytes` };
    }
    if (volumePath) return await writeVolumeFile(volumePath, operation.payload.name, content);
    const realPath = join(toRealPath(operation.payload.path), operation.payload.name);
    // Sovrascrivere un file esistente è il comportamento atteso di un upload,
    // ma mai sopra una directory.
    try {
      const existing = await fs.lstat(realPath);
      if (existing.isDirectory()) {
        return { ok: false, error: "a directory with that name already exists" };
      }
    } catch {
      // il target non esiste: ok
    }
    await fs.writeFile(realPath, content);
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

/** Guardie comuni a copy e move: la sorgente non può essere la root e una
 * directory non può finire dentro se stessa o in un proprio discendente.
 * Il confronto avviene sui path virtuali, già normalizzati dallo schema. */
function transferGuard(source: string, destinationDir: string): string | null {
  if (source === "/") {
    return "cannot copy or move the filesystem root";
  }
  if (destinationDir === source || destinationDir.startsWith(`${source}/`)) {
    return "cannot copy or move a directory into itself";
  }
  return null;
}

async function transferTarget(
  source: string,
  destinationDir: string,
): Promise<{ realSource: string; realTarget: string } | { error: string }> {
  const guard = transferGuard(source, destinationDir);
  if (guard) {
    return { error: guard };
  }
  const name = source.split("/").at(-1)!;
  const realSource = toRealPath(source);
  const realTarget = join(toRealPath(destinationDir), name);
  try {
    await fs.lstat(realTarget);
    return { error: "an entry with that name already exists" };
  } catch {
    // il target non esiste: ok
  }
  return { realSource, realTarget };
}

/** Copy e move fra domini diversi (host↔volume, volume↔volume) richiederebbero
 * di far transitare i dati per l'host: per ora sono supportati solo trasferimenti
 * dentro lo stesso volume, il resto viene rifiutato con un errore chiaro. */
function volumeTransfer(
  source: string,
  destinationDir: string,
  mode: "copy" | "move",
): Promise<AdapterOutcome<null>> | null {
  const sourceVolume = parseVolumePath(source);
  const destinationVolume = parseVolumePath(destinationDir);
  if (!sourceVolume && !destinationVolume) return null;
  if (sourceVolume === "volumes-root") {
    return Promise.resolve({ ok: false, error: "cannot copy or move the volumes root" });
  }
  if (
    !sourceVolume ||
    !destinationVolume ||
    destinationVolume === "volumes-root" ||
    sourceVolume.volume !== destinationVolume.volume
  ) {
    return Promise.resolve({
      ok: false,
      error: "copying or moving between a volume and other locations is not supported",
    });
  }
  return transferVolumeEntry(sourceVolume, destinationVolume, mode);
}

async function copyEntry(operation: FsCopyOperation): Promise<AdapterOutcome<null>> {
  const viaVolume = volumeTransfer(
    operation.payload.source,
    operation.payload.destinationDir,
    "copy",
  );
  if (viaVolume) return viaVolume;
  try {
    const target = await transferTarget(
      operation.payload.source,
      operation.payload.destinationDir,
    );
    if ("error" in target) {
      return { ok: false, error: target.error };
    }
    await fs.cp(target.realSource, target.realTarget, {
      recursive: true,
      force: false,
      errorOnExist: true,
    });
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

async function moveEntry(operation: FsMoveOperation): Promise<AdapterOutcome<null>> {
  const viaVolume = volumeTransfer(
    operation.payload.source,
    operation.payload.destinationDir,
    "move",
  );
  if (viaVolume) return viaVolume;
  try {
    const target = await transferTarget(
      operation.payload.source,
      operation.payload.destinationDir,
    );
    if ("error" in target) {
      return { ok: false, error: target.error };
    }
    try {
      await fs.rename(target.realSource, target.realTarget);
    } catch (error) {
      // rename non attraversa i filesystem: fallback copia + rimozione.
      if ((error as NodeJS.ErrnoException)?.code !== "EXDEV") {
        throw error;
      }
      await fs.cp(target.realSource, target.realTarget, {
        recursive: true,
        force: false,
        errorOnExist: true,
      });
      await fs.rm(target.realSource, { recursive: true });
    }
    return { ok: true, result: null };
  } catch (error) {
    return { ok: false, error: describeFsError(error) };
  }
}

/** Le operazioni fs usano solo node:fs, già portabile: entrambi gli adapter
 * condividono questa implementazione invece di duplicarla. */
export const fsAdapterMethods: Pick<
  AgentAdapter,
  | "listFiles"
  | "makeDirectory"
  | "renameEntry"
  | "deleteEntry"
  | "readFile"
  | "writeFile"
  | "copyEntry"
  | "moveEntry"
> = {
  listFiles: listDirectory,
  makeDirectory,
  renameEntry,
  deleteEntry,
  readFile: readFileContent,
  writeFile: writeFileContent,
  copyEntry,
  moveEntry,
};
