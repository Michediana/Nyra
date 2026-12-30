/** SiteAppVariable in @nyra/protocol. */
export type AppVariable = { name: string; value: string };

const LINE =
  /^[ \t]*(?:export[ \t]+)?([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*("(?:\\[\s\S]|[^"\\])*"|'[^']*'|`[^`]*`|[^\r\n]*)/gm;

/** Legge un file .env come fa dotenv: commenti, virgolette e valori su più righe. */
export function parseEnv(text: string): AppVariable[] {
  const found = new Map<string, string>();
  for (const [, name = "", raw = ""] of text.replaceAll("\r\n", "\n").matchAll(LINE)) {
    let value = raw.trim();
    const quote = value[0];
    if (value.length > 1 && (quote === '"' || quote === "'" || quote === "`") && value.endsWith(quote)) {
      value = value.slice(1, -1);
      if (quote === '"') {
        value = value.replace(/\\([\s\S])/g, (_, c: string) =>
          c === "n" ? "\n" : c === "r" ? "" : c === "t" ? "\t" : c,
        );
      }
    } else {
      value = value.replace(/(^|\s)#.*$/, "").trim();
    }
    found.set(name, value);
  }
  return [...found].map(([name, value]) => ({ name, value }));
}

/** Perché un nome non va bene, o null. */
export function variableProblem(name: string, all: AppVariable[], reserved: string[]): string | null {
  if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) {
    return "Il nome può avere solo lettere, cifre e _, e non inizia con una cifra.";
  }
  if (reserved.includes(name)) return `${name} la imposta Nyra.`;
  return all.filter((row) => row.name === name).length > 1 ? `${name} compare due volte.` : null;
}
