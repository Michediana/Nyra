import { PackageIcon } from "lucide-react";

/* Loghi ufficiali, in public/app-icons: provenienza e licenze in CREDITS.txt.
 * La chiave è l'id dell'app in stack.ts, o la family in catalog.ts. */
const LOGOS: Record<string, string> = {
  nginx: "/app-icons/nginx.svg",
  apache: "/app-icons/apache.svg",
  openlitespeed: "/app-icons/openlitespeed.png",
  php: "/app-icons/php.svg",
  lsphp: "/app-icons/php.svg",
  frankenphp: "/app-icons/frankenphp.svg",
  node: "/app-icons/node.svg",
  mariadb: "/app-icons/mariadb.svg",
  mysql: "/app-icons/mysql.svg",
  postgresql: "/app-icons/postgresql.svg",
  mongodb: "/app-icons/mongodb.svg",
  redis: "/app-icons/redis.svg",
};

/** Il logo di un'app. Decorativo: il nome gli sta sempre accanto. Lo sfondo è
 * bianco anche nel tema scuro, dove MySQL e MariaDB non si vedrebbero. */
export function AppIcon({ app }: { app: string }) {
  const logo = LOGOS[app];
  return (
    <span className="flex size-11 shrink-0 items-center justify-center rounded-lg bg-white p-1.5 text-slate-500 shadow-card ring-1 ring-foreground/10">
      {logo ? (
        <img src={logo} alt="" className="size-full object-contain" />
      ) : (
        <PackageIcon className="size-5" />
      )}
    </span>
  );
}
