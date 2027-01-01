import { useState } from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Label } from "~/components/ui/label";
import { Switch } from "~/components/ui/switch";
import type { Site } from "~/lib/sites";

/** Cosa si ferma oltre al traffico. */
function stops(site: Site): string {
  if (site.kind === "node") return "Si fermano anche l'app e le attività pianificate.";
  if (site.kind === "php") return "Si fermano anche PHP, le code e le attività pianificate.";
  if (site.kind === "proxy") return "L'app a cui passa le richieste resta accesa: Nyra non la gestisce.";
  return "Si fermano anche le attività pianificate.";
}

/** Sospende o riattiva un sito; prima di sospendere chiede conferma. */
export function SiteSwitch({
  site,
  disabled,
  onChange,
}: {
  site: Site;
  disabled: boolean;
  onChange: (enabled: boolean) => void;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <>
      <Label className="font-normal">
        <Switch
          checked={site.enabled}
          disabled={disabled}
          aria-label={`${site.domain} attivo`}
          onCheckedChange={(enabled) => (enabled ? onChange(true) : setAsking(true))}
        />
        {site.enabled ? "Attivo" : "Sospeso"}
      </Label>
      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Sospendere {site.domain}?</AlertDialogTitle>
            <AlertDialogDescription>
              I visitatori vedranno la pagina &quot;Sito sospeso&quot;. {stops(site)} File, database
              e impostazioni restano: puoi riattivarlo quando vuoi.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => onChange(false)}>
              Sospendi
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
