import { apiFetch } from "~/lib/api";

export type Favorite = { path: string; name: string; type: "directory" | "file" };

const ENDPOINT = "/api/files/favorites";

/** Senza preferiti il file manager funziona lo stesso: un errore vale "nessuno". */
export async function loadFavorites(): Promise<Favorite[]> {
  return readFavorites().catch(() => []);
}

async function readFavorites(): Promise<Favorite[]> {
  const response = await apiFetch(ENDPOINT);
  if (!response.ok) throw new Error(`lettura dei preferiti non riuscita (HTTP ${response.status})`);
  return ((await response.json()) as { favorites: Favorite[] }).favorites;
}

export async function saveFavorites(favorites: Favorite[]): Promise<void> {
  const response = await apiFetch(ENDPOINT, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ favorites }),
  }).catch(() => {
    throw new Error("server non raggiungibile");
  });
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    throw new Error(body?.error ?? `salvataggio dei preferiti non riuscito (HTTP ${response.status})`);
  }
}

/** Rilegge l'elenco prima di cambiarlo: può essere stato modificato da un'altra finestra. */
async function changeFavorites(change: (favorites: Favorite[]) => Favorite[]): Promise<void> {
  const current = await readFavorites();
  const next = change(current);
  if (JSON.stringify(next) !== JSON.stringify(current)) await saveFavorites(next);
}

export const addFavorites = (added: Favorite[]) =>
  changeFavorites((current) => [
    ...current,
    ...added.filter((item) => !current.some((favorite) => favorite.path === item.path)),
  ]);

export const removeFavorites = (paths: string[]) =>
  changeFavorites((current) => current.filter((favorite) => !paths.includes(favorite.path)));

/** Dopo aver rinominato o spostato qualcosa i preferiti lo seguono. */
export const relocateFavorites = (from: string, to: string) =>
  changeFavorites((current) =>
    current.map((favorite) => {
      if (favorite.path !== from && !favorite.path.startsWith(`${from}/`)) return favorite;
      const path = to + favorite.path.slice(from.length);
      const oldName = favorite.path.split("/").at(-1);
      return { ...favorite, path, name: favorite.name === oldName ? path.split("/").at(-1)! : favorite.name };
    }),
  ).catch(() => {}); // l'operazione sul file è riuscita: conta quella
