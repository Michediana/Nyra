import { cn } from "~/lib/utils";

export type MeterSeverity = "ok" | "warning" | "danger";

/**
 * Barra d'uso: il riempimento porta la severità, la traccia resta uno step
 * più chiaro della stessa tinta così lo stato si legge su tutta la barra.
 */
export function UsageMeter({
  percent,
  criticalWhenLow = false,
  severity: chosen,
  label,
}: {
  percent: number;
  /** Per barre che mostrano spazio/risorse libere: l'allarme scatta quando il valore è basso. */
  criticalWhenLow?: boolean;
  /** Se manca dipende da quanto è piena. */
  severity?: MeterSeverity;
  label?: string;
}) {
  const clamped = Math.min(100, Math.max(0, percent));
  const risk = criticalWhenLow ? 100 - clamped : clamped;
  const severity = chosen ?? (risk >= 90 ? "danger" : risk >= 75 ? "warning" : "ok");
  return (
    <div
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(clamped)}
      className={cn(
        "h-2 w-full rounded-full",
        severity === "danger" && "bg-red-600/20",
        severity === "warning" && "bg-amber-500/20",
        severity === "ok" && "bg-primary/15",
      )}
    >
      <div
        className={cn(
          "h-full rounded-full",
          severity === "danger" && "bg-red-600 shadow-[0_0_12px_-2px] shadow-red-600/70",
          severity === "warning" && "bg-amber-500 shadow-[0_0_12px_-2px] shadow-amber-500/70",
          severity === "ok" && "brand-gradient shadow-glow",
        )}
        style={{ width: `${clamped}%` }}
      />
    </div>
  );
}
