import { useSyncExternalStore } from "react";

export type Theme = "light" | "dark" | "system";

const STORAGE_KEY = "nyra-theme";
const DARK_QUERY = "(prefers-color-scheme: dark)";

/**
 * Va in linea nell'head: mette la classe prima che la pagina si disegni,
 * altrimenti chi usa il tema scuro vedrebbe un lampo bianco.
 */
export const themeScript = `(function(){var t=null;try{t=localStorage.getItem("${STORAGE_KEY}")}catch(e){}document.documentElement.classList.toggle("dark",t==="dark"||(t!=="light"&&matchMedia("${DARK_QUERY}").matches))})()`;

function readTheme(): Theme {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    return stored === "light" || stored === "dark" ? stored : "system";
  } catch {
    return "system"; // archivio del browser bloccato
  }
}

let theme: Theme = typeof window === "undefined" ? "system" : readTheme();
const listeners = new Set<() => void>();

const isDark = () =>
  theme === "dark" || (theme === "system" && window.matchMedia(DARK_QUERY).matches);

function apply() {
  document.documentElement.classList.toggle("dark", isDark());
  listeners.forEach((listener) => listener());
}

if (typeof window !== "undefined") {
  window.matchMedia(DARK_QUERY).addEventListener("change", apply);
  // Scelta cambiata in un'altra scheda (key è null se l'archivio viene svuotato)
  window.addEventListener("storage", (event) => {
    if (event.key !== STORAGE_KEY && event.key !== null) return;
    theme = readTheme();
    apply();
  });
}

export function setTheme(next: Theme) {
  theme = next;
  try {
    localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // la scelta vale fino alla chiusura della pagina
  }
  apply();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** La scelta dell'utente. */
export const useTheme = () =>
  useSyncExternalStore(subscribe, () => theme, (): Theme => "system");

/** Il tema effettivo, per i componenti che non usano le classi CSS. */
export const useIsDark = () => useSyncExternalStore(subscribe, isDark, () => false);
