export function formatBytes(bytes: number): string {
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toLocaleString("it-IT", { maximumFractionDigits: 1 })} ${units[unit]}`;
}

export function formatUptime(seconds: number): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}g ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return minutes > 0 ? `${minutes}m` : "meno di 1m";
}

/** Tempo passato da una data. */
export const formatElapsed = (since: string) =>
  formatUptime(Math.max(0, (Date.now() - new Date(since).getTime()) / 1000));

export function formatPercent(percent: number): string {
  return `${percent.toLocaleString("it-IT", { maximumFractionDigits: 1 })}%`;
}

export const formatMs = (value: number) =>
  value >= 1000
    ? `${(value / 1000).toLocaleString("it-IT", { maximumFractionDigits: 1 })} s`
    : `${Math.round(value)} ms`;
