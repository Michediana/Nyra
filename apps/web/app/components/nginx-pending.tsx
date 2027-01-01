import { Link } from "react-router";

/** I siti sono preparati, ma nginx non è ancora installato e nessuno risponde. */
export function NginxPending() {
  return (
    <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400">
      Nginx non è ancora installato: puoi preparare tutto, ma i siti non rispondono finché non lo
      installi. Quando le porte 80 e 443 sono libere,{" "}
      <Link to="/apps" className="font-medium underline underline-offset-4">
        installalo dall&apos;App Store
      </Link>{" "}
      e i siti attivi andranno online da soli.
    </div>
  );
}
