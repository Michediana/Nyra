import { cn } from "~/lib/utils";

/*
 * I file stanno in public/, copie di quelli nella cartella principale del repo.
 * Sono immagini e non SVG in linea: bagliori e maschere usano id fissi, che
 * ripetuti nella stessa pagina si pesterebbero i piedi.
 */
function ThemedLogo({ light, dark, className }: { light: string; dark: string; className?: string }) {
  return (
    <>
      <img src={light} alt="Nyra" className={cn("max-w-none shrink-0 dark:hidden", className)} />
      <img src={dark} alt="Nyra" className={cn("hidden max-w-none shrink-0 dark:block", className)} />
    </>
  );
}

/**
 * Logo orizzontale. Alto 40px ha il simbolo largo 32 e 5px di margine per
 * l'alone, tolti a sinistra: un contenitore da 32px che taglia il resto, come
 * la sidenav chiusa, mostra solo il simbolo.
 */
export function NyraLogoHorizontal() {
  return (
    <ThemedLogo
      light="/logo_horizontal.svg"
      dark="/logo_horizontal_dark.svg"
      className="-ml-[5px] h-10 w-auto"
    />
  );
}

/** Logo completo, per le pagine fuori dal pannello (accesso, primo avvio). */
export function NyraLogo({ className }: { className?: string }) {
  return (
    <ThemedLogo
      light="/logo.svg"
      dark="/logo_dark.svg"
      className={cn("size-40 self-center", className)}
    />
  );
}
