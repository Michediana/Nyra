import { execFile } from "node:child_process";

export type ExecResult = { code: number; stdout: string; stderr: string };

/** Come runCommand ma senza mappare l'uscita non-zero su errore: per le query
 * di stato "pacchetto non installato" o "servizio inattivo" non sono guasti. */
export function query(binary: string, args: string[]): Promise<ExecResult> {
  return new Promise((resolve) => {
    execFile(binary, args, { maxBuffer: 10 * 1024 * 1024 }, (error, stdout, stderr) => {
      const code = error ? (typeof error.code === "number" ? error.code : 1) : 0;
      // spawn falliti (es. binario assente, ENOENT) non producono stderr:
      // il messaggio dell'errore è l'unica diagnostica disponibile
      const stderrText = stderr.toString() || (error ? error.message : "");
      resolve({ code, stdout: stdout.toString(), stderr: stderrText });
    });
  });
}
