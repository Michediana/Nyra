import { execFile } from "node:child_process";

export type ExecResult = { code: number; stdout: string; stderr: string };

/** Come runCommand ma senza mappare l'uscita non-zero su errore: per le query
 * di stato "pacchetto non installato" o "servizio inattivo" non sono guasti. */
export function query(binary: string, args: string[]): Promise<ExecResult> {
  return queryWithInput(binary, args, null);
}

/** Come query, ma scrive `input` sullo stdin del processo (es. upload di file
 * dentro un container helper). Con input null lo stdin viene chiuso subito. */
export function queryWithInput(
  binary: string,
  args: string[],
  input: Buffer | null,
): Promise<ExecResult> {
  return new Promise((resolve) => {
    const child = execFile(
      binary,
      args,
      { maxBuffer: 10 * 1024 * 1024 },
      (error, stdout, stderr) => {
        const code = error ? (typeof error.code === "number" ? error.code : 1) : 0;
        // spawn falliti (es. binario assente, ENOENT) non producono stderr:
        // il messaggio dell'errore è l'unica diagnostica disponibile
        const stderrText = stderr.toString() || (error ? error.message : "");
        resolve({ code, stdout: stdout.toString(), stderr: stderrText });
      },
    );
    // EPIPE se il processo esce prima di leggere tutto lo stdin: l'esito
    // arriva comunque dalla callback, l'errore di scrittura non va propagato
    child.stdin?.on("error", () => {});
    if (input) {
      child.stdin?.end(input);
    } else {
      child.stdin?.end();
    }
  });
}
