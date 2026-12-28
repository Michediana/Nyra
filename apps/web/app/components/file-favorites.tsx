import { useEffect, useState } from "react";
import { ArrowDownIcon, ArrowUpIcon, FileIcon, FolderIcon, SettingsIcon, StarIcon, XIcon } from "lucide-react";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu";
import { Input } from "~/components/ui/input";
import { saveFavorites, type Favorite } from "~/lib/favorites";

const TypeIcon = ({ type }: { type: Favorite["type"] }) =>
  type === "directory" ? <FolderIcon className="size-4 shrink-0" /> : <FileIcon className="size-4 shrink-0" />;

export function FileFavorites({
  favorites,
  onOpen,
  onSaved,
}: {
  favorites: Favorite[];
  onOpen: (favorite: Favorite) => void;
  onSaved: () => void;
}) {
  const [managing, setManaging] = useState(false);
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm">
            <StarIcon data-icon="inline-start" />
            Preferiti
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="max-h-96 w-72 overflow-y-auto">
          {favorites.length === 0 ? (
            <p className="px-2 py-1.5 text-sm text-muted-foreground">
              Nessun preferito. Aggiungi una cartella con la stella accanto al percorso, oppure un elemento con il
              tasto destro.
            </p>
          ) : (
            <>
              {favorites.map((favorite) => (
                <DropdownMenuItem key={favorite.path} title={favorite.path} onSelect={() => onOpen(favorite)}>
                  <TypeIcon type={favorite.type} />
                  <span className="min-w-0">
                    <span className="block truncate">{favorite.name}</span>
                    <span className="block truncate font-mono text-xs text-muted-foreground">{favorite.path}</span>
                  </span>
                </DropdownMenuItem>
              ))}
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => setManaging(true)}>
                <SettingsIcon />
                Gestisci preferiti…
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <ManageDialog open={managing} onOpenChange={setManaging} favorites={favorites} onSaved={onSaved} />
    </>
  );
}

function ManageDialog({
  open,
  onOpenChange,
  favorites,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  favorites: Favorite[];
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState(favorites);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    if (!open) return;
    setDraft(favorites);
    setError(null);
    // solo all'apertura: un aggiornamento della pagina non deve cancellare le modifiche
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const move = (index: number, by: number) =>
    setDraft((previous) => {
      const next = [...previous];
      [next[index], next[index + by]] = [next[index + by]!, next[index]!];
      return next;
    });

  const save = async () => {
    setSaving(true);
    setError(null);
    try {
      await saveFavorites(draft);
      onSaved();
      onOpenChange(false);
    } catch (reason) {
      setError((reason as Error).message);
    }
    setSaving(false);
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <form
          className="contents"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <DialogHeader>
            <DialogTitle>Gestisci preferiti</DialogTitle>
            <DialogDescription>
              Cambia nome e ordine, o togli quelli che non servono. I file restano dove sono.
            </DialogDescription>
          </DialogHeader>
          <ul className="flex max-h-96 flex-col gap-3 overflow-y-auto p-1">
            {draft.length === 0 ? <li className="text-sm text-muted-foreground">Nessun preferito.</li> : null}
            {draft.map((favorite, index) => (
              <li key={favorite.path} className="flex items-center gap-1">
                <TypeIcon type={favorite.type} />
                <div className="ml-1 min-w-0 flex-1">
                  <Input
                    aria-label={`Nome di ${favorite.path}`}
                    value={favorite.name}
                    maxLength={100}
                    autoComplete="off"
                    data-1p-ignore
                    required
                    onChange={(event) => {
                      const name = event.target.value;
                      setDraft((previous) =>
                        previous.map((item) => (item.path === favorite.path ? { ...item, name } : item)),
                      );
                    }}
                  />
                  <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={favorite.path}>
                    {favorite.path}
                  </p>
                </div>
                <Button type="button" variant="ghost" size="icon" className="size-8" disabled={index === 0} onClick={() => move(index, -1)}>
                  <ArrowUpIcon />
                  <span className="sr-only">Sposta su {favorite.name}</span>
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-8"
                  disabled={index === draft.length - 1}
                  onClick={() => move(index, 1)}
                >
                  <ArrowDownIcon />
                  <span className="sr-only">Sposta giù {favorite.name}</span>
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-8"
                  onClick={() => setDraft((previous) => previous.filter((item) => item.path !== favorite.path))}
                >
                  <XIcon />
                  <span className="sr-only">Togli {favorite.name} dai preferiti</span>
                </Button>
              </li>
            ))}
          </ul>
          {error ? <p className="text-sm text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Annulla
            </Button>
            <Button type="submit" disabled={saving}>
              {saving ? "Salvo…" : "Salva"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
