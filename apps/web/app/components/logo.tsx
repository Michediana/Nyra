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

/**
 * Le linee di luce del nastro, stese sullo sfondo delle pagine di accesso.
 * Il contenitore deve essere `relative isolate`.
 */
export function BrandLines() {
  return (
    <svg
      viewBox="0 0 100 100"
      preserveAspectRatio="none"
      aria-hidden="true"
      className="pointer-events-none absolute inset-0 -z-10 size-full opacity-35 dark:opacity-45"
    >
      <defs>
        <linearGradient id="brand-lines" gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="100" y2="0">
          <stop offset="0" stopColor="var(--brand-from)" stopOpacity="0" />
          <stop offset="0.25" stopColor="var(--brand-from)" />
          <stop offset="0.5" stopColor="var(--brand-via)" />
          <stop offset="0.8" stopColor="var(--brand-to)" />
          <stop offset="1" stopColor="var(--brand-to)" stopOpacity="0" />
        </linearGradient>
      </defs>
      <g fill="none" stroke="url(#brand-lines)">
        {Array.from({ length: 9 }, (_, i) => (
          <path
            key={i}
            vectorEffect="non-scaling-stroke"
            d={`M0 ${8 + i * 4} C 45 ${8 + i * 4}, 55 ${60 + i * 4}, 100 ${60 + i * 4}`}
          />
        ))}
      </g>
    </svg>
  );
}
