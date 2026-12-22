import { execFile } from "node:child_process";
import os from "node:os";
import { promisify } from "node:util";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { requireAuth } from "../auth/current-user.js";
import { listProcesses } from "../processes.js";

const execFileAsync = promisify(execFile);

type CpuSample = { idle: number; total: number };

function sampleCpuTimes(): CpuSample {
  let idle = 0;
  let total = 0;
  for (const cpu of os.cpus()) {
    idle += cpu.times.idle;
    total += cpu.times.user + cpu.times.nice + cpu.times.sys + cpu.times.irq + cpu.times.idle;
  }
  return { idle, total };
}

/** Percentuale d'uso CPU calcolata su due campioni a breve distanza. */
async function measureCpuUsage(): Promise<number> {
  const start = sampleCpuTimes();
  await new Promise((resolve) => setTimeout(resolve, 250));
  const end = sampleCpuTimes();
  const totalDelta = end.total - start.total;
  if (totalDelta <= 0) return 0;
  const idleDelta = end.idle - start.idle;
  const usage = ((totalDelta - idleDelta) / totalDelta) * 100;
  return Math.min(100, Math.max(0, usage));
}

export type DiskMetrics = {
  filesystem: string;
  mountpoint: string;
  totalBytes: number;
  usedBytes: number;
  availableBytes: number;
  usedPercent: number;
};

/** Volumi di sistema macOS e pseudo-filesystem che non interessano in dashboard. */
function isNoiseMount(filesystem: string, mountpoint: string): boolean {
  if (!filesystem.startsWith("/dev/")) return true;
  if (filesystem.startsWith("/dev/loop")) return true;
  if (mountpoint.startsWith("/System/Volumes/")) return true;
  if (mountpoint.startsWith("/private/var/vm")) return true;
  if (mountpoint.startsWith("/boot")) return true;
  return false;
}

async function listDisksUnix(): Promise<DiskMetrics[]> {
  const { stdout } = await execFileAsync("df", ["-kP"]);
  const disks: DiskMetrics[] = [];
  const seenDevices = new Set<string>();
  for (const line of stdout.trim().split("\n").slice(1)) {
    const parts = line.trim().split(/\s+/);
    if (parts.length < 6) continue;
    const [filesystem = "", blocks = "", used = "", available = ""] = parts;
    const mountpoint = parts.slice(5).join(" ");
    if (isNoiseMount(filesystem, mountpoint)) continue;
    if (seenDevices.has(filesystem)) continue;
    seenDevices.add(filesystem);
    const totalBytes = Number(blocks) * 1024;
    const usedBytes = Number(used) * 1024;
    const availableBytes = Number(available) * 1024;
    if (!Number.isFinite(totalBytes) || totalBytes <= 0) continue;
    disks.push({
      filesystem,
      mountpoint,
      totalBytes,
      usedBytes,
      availableBytes,
      // usato/(usato+disponibile): esclude lo spazio riservato, come fa df
      usedPercent: (usedBytes / Math.max(1, usedBytes + availableBytes)) * 100,
    });
  }
  return disks;
}

async function listDisksWindows(): Promise<DiskMetrics[]> {
  const { stdout } = await execFileAsync("powershell.exe", [
    "-NoProfile",
    "-Command",
    "Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' | Select-Object DeviceID,Size,FreeSpace | ConvertTo-Json -Compress",
  ]);
  const parsed = JSON.parse(stdout) as
    | { DeviceID: string; Size: number; FreeSpace: number }
    | Array<{ DeviceID: string; Size: number; FreeSpace: number }>;
  const entries = Array.isArray(parsed) ? parsed : [parsed];
  return entries
    .filter((entry) => Number(entry.Size) > 0)
    .map((entry) => {
      const totalBytes = Number(entry.Size);
      const availableBytes = Number(entry.FreeSpace);
      const usedBytes = totalBytes - availableBytes;
      return {
        filesystem: entry.DeviceID,
        mountpoint: entry.DeviceID,
        totalBytes,
        usedBytes,
        availableBytes,
        usedPercent: (usedBytes / totalBytes) * 100,
      };
    });
}

async function listDisks(): Promise<DiskMetrics[]> {
  try {
    return process.platform === "win32" ? await listDisksWindows() : await listDisksUnix();
  } catch {
    return [];
  }
}

export const systemRoutes: FastifyPluginAsyncZod = async (app) => {
  // Fuori dal rate limit: il polling si somma a quello delle metriche e insieme
  // supererebbero la soglia globale. La lettura è condivisa tra i client.
  app.get(
    "/api/system/processes",
    { preHandler: requireAuth, config: { rateLimit: false } },
    async () => ({ processes: await listProcesses() }),
  );

  app.get("/api/system/metrics", { preHandler: requireAuth }, async () => {
    const [cpuUsagePercent, disks] = await Promise.all([measureCpuUsage(), listDisks()]);
    const [one = 0, five = 0, fifteen = 0] = os.loadavg();
    const cpus = os.cpus();
    const totalBytes = os.totalmem();
    const freeBytes = os.freemem();
    const usedBytes = totalBytes - freeBytes;
    return {
      hostname: os.hostname(),
      platform: process.platform,
      uptimeSeconds: os.uptime(),
      loadAverage: { one, five, fifteen },
      cpu: {
        usagePercent: cpuUsagePercent,
        cores: cpus.length,
        model: cpus[0]?.model ?? "sconosciuto",
      },
      memory: {
        totalBytes,
        freeBytes,
        usedBytes,
        usedPercent: totalBytes > 0 ? (usedBytes / totalBytes) * 100 : 0,
      },
      disks,
    };
  });
};
