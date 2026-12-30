import { Badge } from "~/components/ui/badge";
import { certificateDays, certificateNeedsAttention, type Site } from "~/lib/sites";

export function SiteSslBadge({ site }: { site: Site }) {
  if (!site.certificateReady) {
    return site.ssl.mode === "none" ? (
      <Badge variant="outline">HTTP</Badge>
    ) : (
      <Badge variant="outline" className="text-amber-600 dark:text-amber-400">
        cert mancante
      </Badge>
    );
  }
  const days = certificateDays(site);
  if (days !== null && days < 0) return <Badge variant="destructive">cert scaduto</Badge>;
  const selfSigned = site.ssl.mode === "selfsigned";
  return (
    <Badge
      variant="secondary"
      className={
        selfSigned || certificateNeedsAttention(site)
          ? "text-amber-600 dark:text-amber-400"
          : "text-emerald-600 dark:text-emerald-400"
      }
    >
      {selfSigned ? "HTTPS autofirmato" : "HTTPS"}
      {days === null ? "" : ` · ${days === 1 ? "1 giorno" : `${days} giorni`}`}
    </Badge>
  );
}
