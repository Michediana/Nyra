import { MAX_FS_FILE_BYTES, type FsListResult, type FsReadResult } from "@nyra/protocol";
import type { AdapterOutcome } from "./adapters/agent-adapter.js";
import { query, queryWithInput } from "./pkg/exec.js";

/** I volumi docker vengono esposti nel file manager sotto questo prefisso
 * virtuale: /@volumes elenca i volumi, /@volumes/<nome>/... naviga dentro un
 * volume. I path host (Docker Desktop tiene i dati in una VM) non funzionano,
 * quindi ogni operazione gira in un container helper usa-e-getta con il
 * volume montato: funziona identico su Linux, macOS e Windows. */
export const VOLUMES_PREFIX = "/@volumes";

const HELPER_IMAGE = process.env.NYRA_VOLUME_FS_IMAGE ?? "busybox:stable";
const MOUNT = "/__nyra_vol";

/** Stesse regole dei nomi di volume docker: mai passare al CLI un nome che
 * potrebbe essere interpretato come flag o spezzare la sintassi di -v. */
const VOLUME_NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$/;

/** Separatore di campo nell'output di stat: un byte di controllo che non può
 * comparire in un nome di file reale (a differenza di | o tab). */
const SEP = "\u{001f}";

export type VolumePath = {
  /** Nome del volume docker. */
  volume: string;
  /** Path POSIX dentro il volume, "/" per la radice. */
  subPath: string;
};

/** Distingue la radice /@volumes (elenco volumi) da un path dentro un volume.
 * Ritorna null se il path non riguarda i volumi (normale fs dell'host). */
export function parseVolumePath(virtualPath: string): VolumePath | "volumes-root" | null {
  if (virtualPath === VOLUMES_PREFIX) return "volumes-root";
  if (!virtualPath.startsWith(`${VOLUMES_PREFIX}/`)) return null;
  const segments = virtualPath.slice(VOLUMES_PREFIX.length + 1).split("/");
  return { volume: segments[0]!, subPath: `/${segments.slice(1).join("/")}` };
}

function containerPath(subPath: string): string {
  return subPath === "/" ? MOUNT : `${MOUNT}${subPath}`;
}

function describeVolumeFsError(stderr: string): string {
  const text = stderr.trim();
  if (/no such file or directory|nonexistent directory/i.test(text)) {
    return "file or directory not found";
  }
  if (/permission denied/i.test(text)) return "permission denied";
  if (/file exists/i.test(text)) return "an entry with that name already exists";
  if (/not empty/i.test(text)) return "directory is not empty";
  if (/is a directory/i.test(text)) return "target is a directory";
  if (/not a directory/i.test(text)) return "target is not a directory";
  if (/not a regular file/i.test(text)) return "target is not a regular file";
  if (/file too large/i.test(text)) {
    return `file is larger than ${MAX_FS_FILE_BYTES} bytes (streaming not supported yet)`;
  }
  if (/cannot connect to the docker daemon|error during connect/i.test(text)) {
    return "il daemon Docker non risponde";
  }
  if (text.includes("ENOENT")) {
    return "Docker non risulta installato (binario docker non trovato)";
  }
  return text || "operation failed";
}

type RunOptions = {
  volume: string;
  script: string;
  /** Argomenti posizionali del wrapper sh ($1, $2, ...): i path passano di
   * qui, mai interpolati nello script, così quoting e injection non esistono. */
  args?: string[];
  readOnly?: boolean;
  input?: Buffer;
};

/** Esegue uno script busybox in un container effimero con il volume montato.
 * L'inspect preliminare evita il side effect di `docker run -v`, che creerebbe
 * silenziosamente un volume inesistente. */
async function runInVolume(
  options: RunOptions,
): Promise<{ ok: true; stdout: string } | { ok: false; error: string }> {
  const { volume, script, args = [], readOnly = false, input } = options;
  if (!VOLUME_NAME.test(volume)) {
    return { ok: false, error: "invalid volume name" };
  }
  const inspect = await query("docker", ["volume", "inspect", volume, "--format", "{{.Name}}"]);
  if (inspect.code !== 0) {
    if (/no such volume/i.test(inspect.stderr)) {
      return { ok: false, error: `volume ${volume} not found` };
    }
    return { ok: false, error: describeVolumeFsError(inspect.stderr) };
  }
  const result = await queryWithInput(
    "docker",
    [
      "run",
      "--rm",
      ...(input ? ["-i"] : []),
      "--network",
      "none",
      "-v",
      `${volume}:${MOUNT}${readOnly ? ":ro" : ""}`,
      HELPER_IMAGE,
      "sh",
      "-c",
      script,
      "sh",
      ...args,
    ],
    input ?? null,
  );
  if (result.code !== 0) {
    return { ok: false, error: describeVolumeFsError(result.stderr) };
  }
  return { ok: true, stdout: result.stdout };
}

function entryTypeFromStat(fileType: string): "directory" | "file" | "symlink" | "other" {
  if (fileType === "directory") return "directory";
  if (fileType.startsWith("regular")) return "file";
  if (fileType === "symbolic link") return "symlink";
  return "other";
}

/** Rende il mode ottale di stat in stile `ls -l`, come formatPermissions
 * dell'implementazione host. */
function formatOctalPermissions(octal: string, type: string): string {
  const mode = Number.parseInt(octal, 8);
  if (Number.isNaN(mode)) return "";
  const typeChar = type === "directory" ? "d" : type === "symlink" ? "l" : "-";
  let out = typeChar;
  for (const shift of [6, 3, 0]) {
    const bits = (mode >> shift) & 0b111;
    out += bits & 0b100 ? "r" : "-";
    out += bits & 0b010 ? "w" : "-";
    out += bits & 0b001 ? "x" : "-";
  }
  return out;
}

function sortEntries(entries: FsListResult["entries"]): FsListResult["entries"] {
  return entries.sort((a, b) => {
    if (a.type === "directory" && b.type !== "directory") return -1;
    if (a.type !== "directory" && b.type === "directory") return 1;
    return a.name.localeCompare(b.name);
  });
}

/** Listing di /@volumes: ogni volume appare come una directory. */
export async function listVolumesAsEntries(): Promise<AdapterOutcome<FsListResult>> {
  const result = await query("docker", ["volume", "ls", "--format", "{{.Name}}"]);
  if (result.code !== 0) {
    return { ok: false, error: describeVolumeFsError(result.stderr) };
  }
  const entries = result.stdout
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((name) => ({
      name,
      type: "directory" as const,
      size: null,
      modifiedAt: "",
      permissions: "",
    }));
  return { ok: true, result: { entries: sortEntries(entries) } };
}

export async function listVolumeDirectory(
  target: VolumePath,
): Promise<AdapterOutcome<FsListResult>> {
  const run = await runInVolume({
    volume: target.volume,
    readOnly: true,
    script: [
      '[ -e "$1" ] || { echo "no such file or directory" >&2; exit 4; }',
      '[ -d "$1" ] || { echo "not a directory" >&2; exit 4; }',
      `find "$1" -maxdepth 1 -mindepth 1 -exec stat -c "%n${SEP}%F${SEP}%s${SEP}%Y${SEP}%a" {} +`,
    ].join("\n"),
    args: [containerPath(target.subPath)],
  });
  if (!run.ok) return run;

  const entries: FsListResult["entries"] = [];
  for (const line of run.stdout.split("\n")) {
    const fields = line.split(SEP);
    // righe malformate (es. nomi con newline): meglio saltarle che rompere
    // l'intero listing
    if (fields.length !== 5) continue;
    const [fullPath, fileType, size, mtime, octalMode] = fields as [
      string,
      string,
      string,
      string,
      string,
    ];
    const name = fullPath.slice(fullPath.lastIndexOf("/") + 1);
    if (!name) continue;
    const type = entryTypeFromStat(fileType);
    const mtimeSeconds = Number.parseInt(mtime, 10);
    entries.push({
      name,
      type,
      size: type === "file" ? Number.parseInt(size, 10) || 0 : null,
      modifiedAt: Number.isNaN(mtimeSeconds) ? "" : new Date(mtimeSeconds * 1000).toISOString(),
      permissions: formatOctalPermissions(octalMode, type),
    });
  }
  return { ok: true, result: { entries: sortEntries(entries) } };
}

export async function makeVolumeDirectory(
  target: VolumePath,
  name: string,
): Promise<AdapterOutcome<null>> {
  const run = await runInVolume({
    volume: target.volume,
    script: 'mkdir "$1"',
    args: [`${containerPath(target.subPath)}/${name}`],
  });
  return run.ok ? { ok: true, result: null } : run;
}

export async function renameVolumeEntry(
  target: VolumePath,
  newName: string,
): Promise<AdapterOutcome<null>> {
  if (target.subPath === "/") {
    return { ok: false, error: "cannot rename the volume root" };
  }
  const source = containerPath(target.subPath);
  const destination = `${source.slice(0, source.lastIndexOf("/"))}/${newName}`;
  const run = await runInVolume({
    volume: target.volume,
    script: [
      '[ -e "$1" ] || [ -L "$1" ] || { echo "no such file or directory" >&2; exit 4; }',
      '[ ! -e "$2" ] && [ ! -L "$2" ] || { echo "file exists" >&2; exit 4; }',
      'mv "$1" "$2"',
    ].join("\n"),
    args: [source, destination],
  });
  return run.ok ? { ok: true, result: null } : run;
}

export async function deleteVolumeEntry(target: VolumePath): Promise<AdapterOutcome<null>> {
  if (target.subPath === "/") {
    return { ok: false, error: "cannot delete the volume root" };
  }
  const run = await runInVolume({
    volume: target.volume,
    // niente rm ricorsivo, come sull'host: cancellare un albero intero merita
    // una conferma dedicata, non un default silenzioso
    script: 'if [ -d "$1" ] && [ ! -L "$1" ]; then rmdir "$1"; else rm "$1"; fi',
    args: [containerPath(target.subPath)],
  });
  return run.ok ? { ok: true, result: null } : run;
}

export async function readVolumeFile(target: VolumePath): Promise<AdapterOutcome<FsReadResult>> {
  const run = await runInVolume({
    volume: target.volume,
    readOnly: true,
    script: [
      '[ -e "$1" ] || { echo "no such file or directory" >&2; exit 4; }',
      '[ ! -L "$1" ] && [ -f "$1" ] || { echo "not a regular file" >&2; exit 4; }',
      `[ "$(stat -c %s "$1")" -le ${MAX_FS_FILE_BYTES} ] || { echo "file too large" >&2; exit 4; }`,
      'base64 "$1"',
    ].join("\n"),
    args: [containerPath(target.subPath)],
  });
  if (!run.ok) return run;
  const name = target.subPath.split("/").at(-1) ?? "download";
  // busybox base64 spezza l'output su più righe
  return { ok: true, result: { name, contentBase64: run.stdout.replace(/\s+/g, "") } };
}

export async function writeVolumeFile(
  target: VolumePath,
  name: string,
  content: Buffer,
): Promise<AdapterOutcome<null>> {
  const run = await runInVolume({
    volume: target.volume,
    // sovrascrivere un file esistente è il comportamento atteso di un upload,
    // ma mai sopra una directory
    script: ['[ ! -d "$1" ] || { echo "is a directory" >&2; exit 4; }', 'cat > "$1"'].join("\n"),
    args: [`${containerPath(target.subPath)}/${name}`],
    input: content,
  });
  return run.ok ? { ok: true, result: null } : run;
}

export async function transferVolumeEntry(
  source: VolumePath,
  destinationDir: VolumePath,
  mode: "copy" | "move",
): Promise<AdapterOutcome<null>> {
  if (source.volume !== destinationDir.volume) {
    return { ok: false, error: "copying or moving between different volumes is not supported" };
  }
  if (source.subPath === "/") {
    return { ok: false, error: "cannot copy or move the volume root" };
  }
  if (
    destinationDir.subPath === source.subPath ||
    destinationDir.subPath.startsWith(`${source.subPath}/`)
  ) {
    return { ok: false, error: "cannot copy or move a directory into itself" };
  }
  const name = source.subPath.split("/").at(-1)!;
  const realSource = containerPath(source.subPath);
  const realTarget = `${containerPath(destinationDir.subPath)}/${name}`;
  const command = mode === "copy" ? 'cp -a "$1" "$2"' : 'mv "$1" "$2"';
  const run = await runInVolume({
    volume: source.volume,
    script: [
      '[ -e "$1" ] || [ -L "$1" ] || { echo "no such file or directory" >&2; exit 4; }',
      '[ ! -e "$2" ] && [ ! -L "$2" ] || { echo "file exists" >&2; exit 4; }',
      command,
    ].join("\n"),
    args: [realSource, realTarget],
  });
  return run.ok ? { ok: true, result: null } : run;
}
