import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import { BackupManager } from "~/components/backup-manager";
import { hasFiles, loadBackups, siteSource, type BackupData } from "~/lib/backups";
import type { Site } from "~/lib/sites";

/** I backup che riguardano un sito: i suoi file e i database collegati. */
export function SiteBackups({
  site,
  isAdmin,
  canOperate,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const [data, setData] = useState<BackupData | null>(null);
  const reload = useCallback(async () => setData(await loadBackups()), []);
  useEffect(() => void reload(), [reload]);

  if (!data) return <p className="text-sm text-muted-foreground">Leggo i backup…</p>;

  const files = siteSource(site.domain);
  const databases = site.databases.flatMap(({ instanceId, name }) => {
    const instance = data.sources.find((item) => item.appId === instanceId);
    return instance ? [{ ...instance, database: name }] : [];
  });
  const mine: BackupData = {
    ...data,
    sources: [...(hasFiles(site) ? [files] : []), ...databases],
    backups: data.backups.filter(
      (backup) =>
        backup.instanceId === files.appId ||
        site.databases.some(
          (item) => item.instanceId === backup.instanceId && item.name === backup.database,
        ),
    ),
  };

  return (
    <BackupManager data={mine} isAdmin={isAdmin} canOperate={canOperate} onChanged={reload}>
      {() => (
        <p className="text-sm text-muted-foreground">
          {data.remote
            ? "Ogni backup viene copiato anche fuori dal server."
            : "I backup restano solo su questo server: se si rompe il disco si perdono."}{" "}
          <Link to="/backups" className="underline underline-offset-4">
            {data.remote ? "Tutti i backup" : "Imposta una copia esterna"}
          </Link>
        </p>
      )}
    </BackupManager>
  );
}
