import { execFile, spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { readdir, readFile } from "node:fs/promises";
import os from "node:os";
import { basename } from "node:path";
import { createInterface } from "node:readline";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

/** Processo come letto dal sistema: il tempo CPU è cumulativo dall'avvio. */
type RawProcess = {
  pid: number;
  name: string;
  /** null dove leggerlo richiede privilegi elevati (Windows). */
  user: string | null;
  cpuMs: number;
  memoryBytes: number;
  /** null dove il sistema non lo espone a basso costo (macOS). */
  threads: number | null;
  /** Distingue due processi che hanno riusato lo stesso PID. */
  startId: string;
};

export type ProcessInfo = Omit<RawProcess, "cpuMs" | "startId"> & {
  /** Percentuale sulla capacità totale della macchina (tutti i core = 100). */
  cpuPercent: number;
};

// ---------------------------------------------------------------- Linux

/** USER_HZ: 100 su tutte le architetture Linux supportate da Node. */
const LINUX_TICK_MS = 10;

async function readLinuxUsers(): Promise<Map<string, string>> {
  const users = new Map<string, string>();
  const passwd = await readFile("/etc/passwd", "utf8").catch(() => "");
  for (const line of passwd.split("\n")) {
    const [name, , uid] = line.split(":");
    if (name && uid) users.set(uid, name);
  }
  return users;
}

async function readLinuxProcess(
  pid: string,
  users: Map<string, string>,
): Promise<RawProcess | null> {
  try {
    const [stat, status, cmdline] = await Promise.all([
      readFile(`/proc/${pid}/stat`, "utf8"),
      readFile(`/proc/${pid}/status`, "utf8"),
      readFile(`/proc/${pid}/cmdline`, "utf8"),
    ]);
    // il nome è tra parentesi e può contenere spazi e parentesi: si taglia sull'ultima
    const comm = stat.slice(stat.indexOf("(") + 1, stat.lastIndexOf(")"));
    const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ");
    const uid = /^Uid:\s+(\d+)/m.exec(status)?.[1] ?? "";
    // il kernel tronca comm a 15 caratteri e Node vi scrive "MainThread":
    // in questi casi il nome giusto è quello dell'eseguibile
    const executable = basename(cmdline.split("\0")[0] ?? "");
    return {
      pid: Number(pid),
      name:
        executable && (comm === "MainThread" || executable.startsWith(comm)) ? executable : comm,
      user: users.get(uid) ?? (uid || null),
      cpuMs: (Number(fields[11]) + Number(fields[12])) * LINUX_TICK_MS,
      // assente per i thread del kernel
      memoryBytes: Number(/^VmRSS:\s+(\d+)/m.exec(status)?.[1] ?? 0) * 1024,
      threads: Number(fields[17]),
      startId: fields[19] ?? "",
    };
  } catch {
    // terminato durante la lettura
    return null;
  }
}

async function readProcessesLinux(): Promise<RawProcess[]> {
  const [entries, users] = await Promise.all([readdir("/proc"), readLinuxUsers()]);
  const processes = await Promise.all(
    entries.filter((entry) => /^\d+$/.test(entry)).map((pid) => readLinuxProcess(pid, users)),
  );
  return processes.filter((process) => process !== null);
}

// ---------------------------------------------------------------- macOS

/** Converte il formato di ps ([[gg-]hh:]mm:ss.cc) in millisecondi. */
function parsePsTime(value: string): number {
  const [days, clock] = value.includes("-") ? value.split("-") : ["0", value];
  const seconds = (clock ?? "").split(":").reduce((total, part) => total * 60 + Number(part), 0);
  return (Number(days) * 86400 + seconds) * 1000;
}

async function readProcessesMac(): Promise<RawProcess[]> {
  const { stdout } = await execFileAsync(
    "ps",
    ["-axo", "pid=,user=,time=,rss=,lstart=,comm="],
    { env: { ...process.env, LC_ALL: "C" }, maxBuffer: 16 * 1024 * 1024 },
  );
  const processes: RawProcess[] = [];
  for (const line of stdout.split("\n")) {
    // lstart è sempre di cinque campi: "Tue Dec 22 10:00:00 2026"
    const match = /^\s*(\d+)\s+(\S+)\s+(\S+)\s+(\d+)\s+((?:\S+\s+){4}\S+)\s+(.+)$/.exec(line);
    if (!match) continue;
    const [, pid = "", user = "", time = "", rss = "", start = "", command = ""] = match;
    processes.push({
      pid: Number(pid),
      name: basename(command.trim()),
      user,
      cpuMs: parsePsTime(time),
      memoryBytes: Number(rss) * 1024,
      threads: null,
      startId: start,
    });
  }
  return processes;
}

// -------------------------------------------------------------- Windows

/**
 * Avviare PowerShell costa più della lettura stessa: se ne tiene uno vivo che
 * risponde a ogni riga su stdin, e lo si chiude quando nessuno guarda più.
 * Se il server muore, stdin si chiude e lo script esce da solo.
 */
const WINDOWS_SCRIPT = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
while ($null -ne [Console]::In.ReadLine()) {
  $out = New-Object System.Text.StringBuilder
  foreach ($p in Get-CimInstance Win32_Process -Property ProcessId,Name,KernelModeTime,UserModeTime,WorkingSetSize,ThreadCount,CreationDate) {
    $start = if ($p.CreationDate) { $p.CreationDate.Ticks } else { 0 }
    [void]$out.Append("$($p.ProcessId)|$($p.KernelModeTime + $p.UserModeTime)|$($p.WorkingSetSize)|$($p.ThreadCount)|$start|$($p.Name)\`n")
  }
  [Console]::Out.Write($out.ToString() + "END\`n")
  [Console]::Out.Flush()
}
`;
const WINDOWS_IDLE_MS = 15_000;
const WINDOWS_TIMEOUT_MS = 15_000;

type WindowsReader = {
  child: ChildProcessWithoutNullStreams;
  lines: string[];
  pending: { resolve: (lines: string[]) => void; reject: (error: Error) => void } | null;
};

let windowsReader: WindowsReader | null = null;
let windowsIdleTimer: NodeJS.Timeout | undefined;

function startWindowsReader(): WindowsReader {
  const child = spawn(
    "powershell.exe",
    ["-NoProfile", "-NonInteractive", "-Command", WINDOWS_SCRIPT],
    { windowsHide: true },
  );
  const reader: WindowsReader = { child, lines: [], pending: null };
  const fail = (error: Error) => {
    if (windowsReader === reader) windowsReader = null;
    reader.pending?.reject(error);
    reader.pending = null;
  };
  child.on("error", fail);
  child.on("exit", () => fail(new Error("lettore dei processi terminato")));
  child.stdin.on("error", fail);
  child.stderr.resume();
  createInterface({ input: child.stdout }).on("line", (line) => {
    if (line !== "END") {
      reader.lines.push(line);
      return;
    }
    reader.pending?.resolve(reader.lines);
    reader.pending = null;
    reader.lines = [];
  });
  return reader;
}

async function readProcessesWindows(): Promise<RawProcess[]> {
  clearTimeout(windowsIdleTimer);
  const reader = (windowsReader ??= startWindowsReader());
  const timeout = setTimeout(() => reader.child.kill(), WINDOWS_TIMEOUT_MS);
  let lines: string[];
  try {
    lines = await new Promise<string[]>((resolve, reject) => {
      reader.pending = { resolve, reject };
      reader.child.stdin.write("\n");
    });
  } finally {
    clearTimeout(timeout);
    windowsIdleTimer = setTimeout(() => {
      windowsReader?.child.kill();
      windowsReader = null;
    }, WINDOWS_IDLE_MS);
    windowsIdleTimer.unref();
  }
  const processes: RawProcess[] = [];
  for (const line of lines) {
    const [pid, cpu, memory, threads, startId = "", ...name] = line.split("|");
    // il PID 0 è "System Idle Process": il suo tempo CPU è quello inutilizzato
    if (!pid || pid === "0") continue;
    processes.push({
      pid: Number(pid),
      name: name.join("|"),
      user: null,
      // unità da 100 ns
      cpuMs: Number(cpu) / 10_000,
      memoryBytes: Number(memory),
      threads: Number(threads),
      startId,
    });
  }
  return processes;
}

// ------------------------------------------------------- Campionamento

type Sample = { takenAt: number; processes: RawProcess[] };

/** Più client aperti condividono la stessa lettura. */
const MIN_INTERVAL_MS = 900;
/** Oltre questa età il campione precedente darebbe una media, non l'uso attuale. */
const MAX_BASELINE_AGE_MS = 10_000;
const FIRST_SAMPLE_GAP_MS = 500;

let lastSample: Sample | null = null;
let lastResult: ProcessInfo[] = [];
let inFlight: Promise<ProcessInfo[]> | null = null;

async function takeSample(): Promise<Sample> {
  const processes =
    process.platform === "win32"
      ? await readProcessesWindows()
      : process.platform === "darwin"
        ? await readProcessesMac()
        : await readProcessesLinux();
  return { takenAt: performance.now(), processes };
}

function computeUsage(before: Sample, after: Sample): ProcessInfo[] {
  const capacityMs = Math.max(1, after.takenAt - before.takenAt) * Math.max(1, os.cpus().length);
  const previous = new Map(before.processes.map((p) => [`${p.pid}:${p.startId}`, p.cpuMs]));
  return after.processes.map(({ cpuMs, startId, ...info }) => {
    // chi non c'era prima è nato nell'intervallo: tutto il suo tempo CPU è recente
    const usedMs = cpuMs - (previous.get(`${info.pid}:${startId}`) ?? 0);
    return { ...info, cpuPercent: Math.min(100, Math.max(0, (usedMs / capacityMs) * 100)) };
  });
}

async function refreshProcesses(): Promise<ProcessInfo[]> {
  let before = lastSample;
  if (!before || performance.now() - before.takenAt > MAX_BASELINE_AGE_MS) {
    before = await takeSample();
    await new Promise((resolve) => setTimeout(resolve, FIRST_SAMPLE_GAP_MS));
  }
  const after = await takeSample();
  lastResult = computeUsage(before, after);
  lastSample = after;
  return lastResult;
}

/** Processi in esecuzione con l'uso di CPU misurato dall'ultima lettura. */
export async function listProcesses(): Promise<ProcessInfo[]> {
  if (lastSample && performance.now() - lastSample.takenAt < MIN_INTERVAL_MS) return lastResult;
  inFlight ??= refreshProcesses().finally(() => {
    inFlight = null;
  });
  return inFlight;
}
