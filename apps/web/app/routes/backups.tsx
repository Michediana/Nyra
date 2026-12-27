import { ArchiveIcon } from "lucide-react";
import { Link, useRevalidator, useRouteLoaderData } from "react-router";
import { BackupManager } from "~/components/backup-manager";
import { RemoteCard } from "~/components/backup-remote";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { loadBackups } from "~/lib/backups";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/backups";

export const clientLoader = loadBackups;

export default function Backups({ loaderData }: Route.ComponentProps) {
  const { backups, remote, sources, error } = loaderData;
  const role = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user.role;
  const isAdmin = role === "admin";
  const canOperate = isAdmin || role === "operator";
  const { revalidate } = useRevalidator();

  if (!error && sources.length === 0 && backups.length === 0 && !remote && !isAdmin) {
    return (
      <Empty className="flex-1 rounded-xl border border-dashed">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ArchiveIcon />
          </EmptyMedia>
          <EmptyTitle>Niente da salvare</EmptyTitle>
          <EmptyDescription>
            I backup riguardano i file dei{" "}
            <Link to="/webserver" className="underline underline-offset-4">
              siti
            </Link>{" "}
            e i database installati dall&apos;
            <Link to="/apps" className="underline underline-offset-4">
              App Store
            </Link>
            .
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <BackupManager data={loaderData} isAdmin={isAdmin} canOperate={canOperate} onChanged={revalidate}>
      {(onJob) =>
        error ? null : (
          <RemoteCard
            remote={remote}
            isAdmin={isAdmin}
            canSync={canOperate}
            onJob={onJob}
            onChanged={() => void revalidate()}
          />
        )
      }
    </BackupManager>
  );
}
