import { useCallback, useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router";

export type FileTab = { id: string; path: string };
type Tabs = { tabs: FileTab[]; active: string };

/** Per scheda del browser: due finestre del pannello non si disturbano. */
const STORAGE_KEY = "nyra-file-tabs";

export const folderHref = (path: string) => `/files?path=${encodeURIComponent(path)}`;

function read(): Tabs | null {
  try {
    const saved = JSON.parse(sessionStorage.getItem(STORAGE_KEY) ?? "null") as Tabs | null;
    return saved && saved.tabs.some((tab) => tab.id === saved.active) ? saved : null;
  } catch {
    return null;
  }
}

/** La cartella da riaprire tornando al file manager. */
export function lastFolder(): string | null {
  const saved = read();
  return saved?.tabs.find((tab) => tab.id === saved.active)?.path ?? null;
}

const newId = () => Math.random().toString(36).slice(2);

/** Ogni scheda è una cartella. Quella attiva segue l'indirizzo della pagina;
 * nella cronologia resta scritto a quale scheda apparteneva ogni passo, così
 * "indietro" torna alla scheda giusta. */
export function useFileTabs(path: string) {
  const location = useLocation();
  const navigate = useNavigate();
  const wanted = (location.state as { tab?: string } | null)?.tab;
  const [saved, setSaved] = useState<Tabs>(() => {
    const id = newId();
    return read() ?? { tabs: [{ id, path }], active: id };
  });

  const active = saved.tabs.some((tab) => tab.id === wanted) ? wanted! : saved.active;
  const tabs = saved.tabs.map((tab) => (tab.id === active && tab.path !== path ? { ...tab, path } : tab));

  useEffect(() => {
    const current = { tabs, active };
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(current));
    setSaved((previous) => (JSON.stringify(previous) === JSON.stringify(current) ? previous : current));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, path, saved]);

  const select = useCallback(
    (tab: FileTab) => navigate(folderHref(tab.path), { state: { tab: tab.id } }),
    [navigate],
  );

  const openTab = (folder: string, background = false) => {
    const tab = { id: newId(), path: folder };
    const position = tabs.findIndex((item) => item.id === active) + 1;
    setSaved({ tabs: [...tabs.slice(0, position), tab, ...tabs.slice(position)], active });
    if (!background) select(tab);
  };

  const closeTab = (id: string) => {
    if (tabs.length === 1) return;
    const position = tabs.findIndex((tab) => tab.id === id);
    const rest = tabs.filter((tab) => tab.id !== id);
    if (id !== active) {
      setSaved({ tabs: rest, active });
      return;
    }
    const neighbour = rest[Math.min(position, rest.length - 1)]!;
    // la scheda chiusa sparisce quando la pagina è già sull'altra
    void Promise.resolve(select(neighbour)).then(() => setSaved({ tabs: rest, active: neighbour.id }));
  };

  return { tabs, active, select, openTab, closeTab };
}
