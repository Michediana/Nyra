import { Link } from "react-router";
import {
  DownloadIcon,
  FileIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  MoreHorizontalIcon,
  PencilIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { Badge } from "~/components/ui/badge";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
import { Button } from "~/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import type { Route } from "./+types/files";

type FileEntry = {
  name: string;
  type: "folder" | "file";
  size: number | null;
  modified: string;
  permissions: string;
};

// Dati demo: da sostituire con un'operazione fs.list esposta dall'agent via @nyra/protocol.
const demoTree: Record<string, FileEntry[]> = {
  "/": [
    { name: "etc", type: "folder", size: null, modified: "2026-06-28T09:12:00Z", permissions: "drwxr-xr-x" },
    { name: "var", type: "folder", size: null, modified: "2026-07-01T22:40:00Z", permissions: "drwxr-xr-x" },
    { name: "srv", type: "folder", size: null, modified: "2026-05-14T16:03:00Z", permissions: "drwxr-xr-x" },
    { name: "README.md", type: "file", size: 1204, modified: "2026-04-02T10:00:00Z", permissions: "-rw-r--r--" },
  ],
  "/etc": [
    { name: "nginx", type: "folder", size: null, modified: "2026-06-28T09:12:00Z", permissions: "drwxr-xr-x" },
    { name: "hosts", type: "file", size: 312, modified: "2026-03-19T08:45:00Z", permissions: "-rw-r--r--" },
    { name: "crontab", type: "file", size: 980, modified: "2026-06-10T13:22:00Z", permissions: "-rw-r--r--" },
  ],
  "/etc/nginx": [
    { name: "nginx.conf", type: "file", size: 2846, modified: "2026-06-28T09:12:00Z", permissions: "-rw-r--r--" },
    { name: "sites-enabled", type: "folder", size: null, modified: "2026-06-28T09:12:00Z", permissions: "drwxr-xr-x" },
  ],
  "/etc/nginx/sites-enabled": [],
  "/var": [
    { name: "www", type: "folder", size: null, modified: "2026-07-01T22:40:00Z", permissions: "drwxr-xr-x" },
    { name: "log", type: "folder", size: null, modified: "2026-07-03T05:00:00Z", permissions: "drwxr-xr-x" },
  ],
  "/var/www": [
    { name: "index.html", type: "file", size: 5120, modified: "2026-07-01T22:40:00Z", permissions: "-rw-r--r--" },
  ],
  "/var/log": [
    { name: "nginx-access.log", type: "file", size: 1048576, modified: "2026-07-03T05:00:00Z", permissions: "-rw-r-----" },
    { name: "nginx-error.log", type: "file", size: 20480, modified: "2026-07-02T23:11:00Z", permissions: "-rw-r-----" },
  ],
  "/srv": [],
};

function normalizePath(raw: string | null): string {
  if (!raw || !raw.startsWith("/")) {
    return "/";
  }
  return raw !== "/" && raw.endsWith("/") ? raw.slice(0, -1) : raw;
}

export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const path = normalizePath(url.searchParams.get("path"));
  const entries = demoTree[path] ?? [];
  return { path, entries };
}

function formatSize(bytes: number | null): string {
  if (bytes === null) {
    return "—";
  }
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(1)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function formatDate(iso: string): string {
  return new Date(iso).toLocaleString("it-IT", {
    dateStyle: "medium",
    timeStyle: "short",
  });
}

function entryHref(path: string, name: string): string {
  const target = path === "/" ? `/${name}` : `${path}/${name}`;
  return `/files?path=${encodeURIComponent(target)}`;
}

export default function Files({ loaderData }: Route.ComponentProps) {
  const { path, entries } = loaderData;
  const segments = path === "/" ? [] : path.slice(1).split("/");

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              {segments.length === 0 ? (
                <BreadcrumbPage>/</BreadcrumbPage>
              ) : (
                <BreadcrumbLink asChild>
                  <Link to="/files">/</Link>
                </BreadcrumbLink>
              )}
            </BreadcrumbItem>
            {segments.map((segment, index) => {
              const target = `/${segments.slice(0, index + 1).join("/")}`;
              const isLast = index === segments.length - 1;
              return (
                <BreadcrumbItem key={target}>
                  <BreadcrumbSeparator />
                  {isLast ? (
                    <BreadcrumbPage>{segment}</BreadcrumbPage>
                  ) : (
                    <BreadcrumbLink asChild>
                      <Link to={`/files?path=${encodeURIComponent(target)}`}>{segment}</Link>
                    </BreadcrumbLink>
                  )}
                </BreadcrumbItem>
              );
            })}
          </BreadcrumbList>
        </Breadcrumb>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" size="sm">
            <FolderPlusIcon data-icon="inline-start" />
            Nuova cartella
          </Button>
          <Button size="sm">
            <UploadIcon data-icon="inline-start" />
            Carica
          </Button>
        </div>
      </div>

      {entries.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <FolderIcon />
            </EmptyMedia>
            <EmptyTitle>Cartella vuota</EmptyTitle>
            <EmptyDescription>
              Non ci sono file in {path}. Carica un file o crea una cartella.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Nome</TableHead>
                <TableHead className="hidden md:table-cell">Permessi</TableHead>
                <TableHead className="hidden sm:table-cell">Dimensione</TableHead>
                <TableHead className="hidden lg:table-cell">Ultima modifica</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((entry) => (
                <TableRow key={entry.name}>
                  <TableCell>
                    {entry.type === "folder" ? (
                      <Link
                        to={entryHref(path, entry.name)}
                        className="flex items-center gap-2 font-medium hover:underline"
                      >
                        <FolderIcon className="size-4 text-muted-foreground" />
                        {entry.name}
                      </Link>
                    ) : (
                      <span className="flex items-center gap-2">
                        {entry.name.endsWith(".log") || entry.name.endsWith(".md") ? (
                          <FileTextIcon className="size-4 text-muted-foreground" />
                        ) : (
                          <FileIcon className="size-4 text-muted-foreground" />
                        )}
                        {entry.name}
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="hidden font-mono text-xs text-muted-foreground md:table-cell">
                    {entry.permissions}
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">
                    {entry.type === "folder" ? (
                      <Badge variant="outline">cartella</Badge>
                    ) : (
                      formatSize(entry.size)
                    )}
                  </TableCell>
                  <TableCell className="hidden text-muted-foreground lg:table-cell">
                    {formatDate(entry.modified)}
                  </TableCell>
                  <TableCell>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon" className="size-8">
                          <MoreHorizontalIcon />
                          <span className="sr-only">Azioni per {entry.name}</span>
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          <DropdownMenuItem>
                            <DownloadIcon />
                            Scarica
                          </DropdownMenuItem>
                          <DropdownMenuItem>
                            <PencilIcon />
                            Rinomina
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                        <DropdownMenuSeparator />
                        <DropdownMenuGroup>
                          <DropdownMenuItem variant="destructive">
                            <Trash2Icon />
                            Elimina
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
