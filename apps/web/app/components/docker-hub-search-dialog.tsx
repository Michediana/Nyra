import { useEffect, useState } from "react";
import { useFetcher } from "react-router";
import { CheckIcon, ChevronsUpDownIcon, DownloadIcon, SearchIcon, StarIcon } from "lucide-react";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Command,
  CommandEmpty,
  CommandInput,
  CommandItem,
  CommandList,
} from "~/components/ui/command";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "~/components/ui/popover";
import { cn } from "~/lib/utils";

type HubImage = {
  name: string;
  description: string;
  stars: number;
  pulls: number;
  official: boolean;
};

const compactNumber = new Intl.NumberFormat("it", { notation: "compact" });

/** Dialog di ricerca sul Docker Hub: interroga la resource route
 * /docker/hub-search (debounced); scegliendo un risultato carica i tag
 * disponibili da /docker/hub-tags, selezionabili accanto al pulsante di pull. */
export function DockerHubSearchDialog({
  open,
  onOpenChange,
  canPull,
  pulling,
  onPull,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  canPull: boolean;
  pulling: boolean;
  onPull: (reference: string) => void;
}) {
  const searchFetcher = useFetcher<{ results?: HubImage[]; error?: string }>();
  const tagsFetcher = useFetcher<{ tags?: string[]; error?: string }>();
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [tag, setTag] = useState("");
  const [tagPickerOpen, setTagPickerOpen] = useState(false);
  const [tagQuery, setTagQuery] = useState("");

  const loadSearch = searchFetcher.load;
  useEffect(() => {
    const q = query.trim();
    if (!q) return;
    const timer = setTimeout(() => {
      void loadSearch(`/docker/hub-search?q=${encodeURIComponent(q)}`);
    }, 400);
    return () => clearTimeout(timer);
  }, [query, loadSearch]);

  // La ricerca dei tag è delegata al Docker Hub (debounced): così qualunque
  // versione è raggiungibile, non solo la prima pagina di risultati.
  const loadTags = tagsFetcher.load;
  useEffect(() => {
    if (!selected) return;
    const q = tagQuery.trim();
    const timer = setTimeout(
      () => {
        const search = new URLSearchParams({ name: selected });
        if (q) search.set("q", q);
        void loadTags(`/docker/hub-tags?${search}`);
      },
      q ? 350 : 0,
    );
    return () => clearTimeout(timer);
  }, [selected, tagQuery, loadTags]);

  const results = searchFetcher.data?.results ?? [];
  const searchError = searchFetcher.data?.error ?? null;
  const searching = searchFetcher.state !== "idle";
  const trimmedQuery = query.trim();
  const loadingTags = tagsFetcher.state !== "idle";
  const tags = tagsFetcher.data?.tags ?? [];
  // Se il caricamento dei tag fallisce o è vuoto, "latest" resta un fallback
  // sensato per il default (ma non come voce di lista fasulla nel picker).
  const effectiveTag = tag || (tags.includes("latest") || tags.length === 0 ? "latest" : tags[0]);

  function selectImage(name: string) {
    if (name === selected) return;
    setSelected(name);
    setTag("");
    setTagQuery("");
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Scarica dal Docker Hub</DialogTitle>
          <DialogDescription>
            Cerca un'immagine sul Docker Hub, scegli il tag e scaricala sul server.
          </DialogDescription>
        </DialogHeader>

        <div className="relative">
          <SearchIcon className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            autoFocus
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="es. nginx, postgres, redis…"
            autoComplete="off"
            className="pl-9"
          />
        </div>

        <div className="max-h-72 overflow-y-auto rounded-lg border">
          {searchError ? (
            <p className="px-4 py-6 text-center text-sm text-destructive">{searchError}</p>
          ) : !trimmedQuery ? (
            <p className="px-4 py-6 text-center text-sm text-muted-foreground">
              Digita per cercare tra le immagini del Docker Hub.
            </p>
          ) : searching && results.length === 0 ? (
            <p className="px-4 py-6 text-center text-sm text-muted-foreground">Ricerca…</p>
          ) : results.length === 0 ? (
            <p className="px-4 py-6 text-center text-sm text-muted-foreground">
              Nessun risultato per «{trimmedQuery}».
            </p>
          ) : (
            <ul className="divide-y">
              {results.map((image) => (
                <li key={image.name}>
                  <button
                    type="button"
                    onClick={() => selectImage(image.name)}
                    data-selected={selected === image.name || undefined}
                    className="flex w-full flex-col gap-0.5 px-3 py-2 text-left hover:bg-accent focus-visible:bg-accent focus-visible:outline-none data-selected:bg-accent"
                  >
                    <span className="flex items-center gap-2">
                      <span className="truncate text-sm font-medium">{image.name}</span>
                      {image.official ? (
                        <Badge variant="secondary" className="shrink-0">
                          ufficiale
                        </Badge>
                      ) : null}
                      <span className="ml-auto flex shrink-0 items-center gap-1 text-xs text-muted-foreground">
                        <StarIcon className="size-3" />
                        {compactNumber.format(image.stars)}
                      </span>
                    </span>
                    {image.description ? (
                      <span className="line-clamp-1 text-xs text-muted-foreground">
                        {image.description}
                      </span>
                    ) : null}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>

        <DialogFooter>
          <div className="flex w-full items-center gap-2">
            <span className="min-w-0 flex-1 truncate text-sm">
              {selected ?? (
                <span className="text-muted-foreground">Seleziona un'immagine</span>
              )}
            </span>
            <Popover open={tagPickerOpen} onOpenChange={setTagPickerOpen}>
              <PopoverTrigger asChild>
                <Button
                  variant="outline"
                  role="combobox"
                  aria-expanded={tagPickerOpen}
                  disabled={!selected}
                  className="w-36 shrink-0 justify-between font-normal"
                >
                  <span className="truncate">
                    {selected ? effectiveTag || "Tag" : "Tag"}
                  </span>
                  <ChevronsUpDownIcon className="size-4 shrink-0 opacity-50" />
                </Button>
              </PopoverTrigger>
              <PopoverContent className="w-56 p-0" align="end">
                {/* Il filtro lo fa il Docker Hub, non cmdk: shouldFilter off. */}
                <Command shouldFilter={false}>
                  <CommandInput
                    value={tagQuery}
                    onValueChange={setTagQuery}
                    placeholder="Cerca un tag…"
                  />
                  <CommandList>
                    <CommandEmpty>
                      {loadingTags ? "Carico tag…" : "Nessun tag trovato."}
                    </CommandEmpty>
                    {tags.map((option) => (
                      <CommandItem
                        key={option}
                        value={option}
                        onSelect={(value) => {
                          setTag(value);
                          setTagPickerOpen(false);
                        }}
                      >
                        <CheckIcon
                          className={cn(
                            "size-4",
                            option === effectiveTag ? "opacity-100" : "opacity-0",
                          )}
                        />
                        {option}
                      </CommandItem>
                    ))}
                  </CommandList>
                </Command>
              </PopoverContent>
            </Popover>
            <Button
              className="shrink-0"
              disabled={!canPull || pulling || !selected || loadingTags || !effectiveTag}
              onClick={() => {
                if (selected && effectiveTag) onPull(`${selected}:${effectiveTag}`);
              }}
            >
              <DownloadIcon data-icon="inline-start" />
              {pulling ? "Avvio…" : "Scarica"}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
