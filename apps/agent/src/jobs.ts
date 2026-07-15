import { randomUUID } from "node:crypto";
import { spawn } from "node:child_process";
import type {
  AppId,
  DockerJob,
  DockerJobKind,
  PkgAction,
  PkgJob,
  SiteJob,
  SiteJobKind,
} from "@nyra/protocol";

/** Passo di un job: un comando esterno (senza shell, come runCommand) oppure
 * una funzione di codice agent fidato (es. scrivere un file di repository).
 * allowFailure marca i passi best-effort (es. fermare un servizio che
 * potrebbe non essere avviato prima di disinstallarlo). */
export type JobStep =
  | {
      label: string;
      binary: string;
      args: string[];
      env?: Record<string, string>;
      allowFailure?: boolean;
    }
  | { label: string; fn: (append: (line: string) => void) => Promise<void> };

type BaseJob = {
  id: string;
  state: "running" | "success" | "error";
  log: string;
  startedAt: string;
  finishedAt: string | null;
  error: string | null;
};

const MAX_LOG_CHARS = 200_000;
const FINISHED_JOB_TTL_MS = 30 * 60 * 1000;

/** Esegue job in background, uno alla volta per runner: apt e docker
 * serializzano già tramite i propri lock, accodare qui eviterebbe solo
 * errori confusi. Runner distinti (pkg, docker) girano in parallelo. */
export class JobRunner<J extends BaseJob> {
  private readonly jobs = new Map<string, J>();
  private activeJobId: string | null = null;

  constructor(private readonly busyError: string) {}

  get(jobId: string): J | undefined {
    return this.jobs.get(jobId);
  }

  start(job: J, steps: JobStep[]): { ok: true; jobId: string } | { ok: false; error: string } {
    if (this.activeJobId !== null) {
      return { ok: false, error: this.busyError };
    }
    this.jobs.set(job.id, job);
    this.activeJobId = job.id;
    void this.run(job, steps);
    return { ok: true, jobId: job.id };
  }

  private append(job: J, text: string): void {
    job.log = (job.log + text).slice(-MAX_LOG_CHARS);
  }

  private async run(job: J, steps: JobStep[]): Promise<void> {
    try {
      for (const step of steps) {
        this.append(job, `\n==> ${step.label}\n`);
        if ("fn" in step) {
          await step.fn((line) => this.append(job, `${line}\n`));
        } else {
          await this.execStep(job, step);
        }
      }
      job.state = "success";
    } catch (error) {
      job.state = "error";
      job.error = error instanceof Error ? error.message : String(error);
      this.append(job, `\nERRORE: ${job.error}\n`);
    } finally {
      job.finishedAt = new Date().toISOString();
      this.activeJobId = null;
      setTimeout(() => this.jobs.delete(job.id), FINISHED_JOB_TTL_MS).unref();
    }
  }

  private execStep(
    job: J,
    step: {
      binary: string;
      args: string[];
      env?: Record<string, string>;
      allowFailure?: boolean;
    },
  ): Promise<void> {
    return new Promise((resolve, reject) => {
      const child = spawn(step.binary, step.args, {
        env: { ...process.env, DEBIAN_FRONTEND: "noninteractive", ...step.env },
      });
      child.stdout.on("data", (chunk: Buffer) => this.append(job, chunk.toString()));
      child.stderr.on("data", (chunk: Buffer) => this.append(job, chunk.toString()));
      child.on("error", reject);
      child.on("close", (code) => {
        if (code === 0) {
          resolve();
        } else if (step.allowFailure) {
          this.append(job, `(passo non riuscito, codice ${code ?? "?"}: proseguo)\n`);
          resolve();
        } else {
          reject(new Error(`${step.binary} è uscito con codice ${code ?? "sconosciuto"}`));
        }
      });
    });
  }
}

export const pkgJobs = new JobRunner<PkgJob>(
  "un'altra operazione sui pacchetti è già in corso: attendi che finisca",
);

export function startPkgJob(
  appId: AppId,
  action: PkgAction,
  steps: JobStep[],
): { ok: true; jobId: string } | { ok: false; error: string } {
  return pkgJobs.start(
    {
      id: randomUUID(),
      appId,
      action,
      state: "running",
      log: "",
      startedAt: new Date().toISOString(),
      finishedAt: null,
      error: null,
    },
    steps,
  );
}

export const dockerJobs = new JobRunner<DockerJob>(
  "un'altra operazione docker è già in corso: attendi che finisca",
);

export function startDockerJob(
  kind: DockerJobKind,
  subject: string,
  steps: JobStep[],
): { ok: true; jobId: string } | { ok: false; error: string } {
  return dockerJobs.start(
    {
      id: randomUUID(),
      kind,
      subject,
      state: "running",
      log: "",
      startedAt: new Date().toISOString(),
      finishedAt: null,
      error: null,
    },
    steps,
  );
}

export const siteJobs = new JobRunner<SiteJob>(
  "un'altra operazione sui siti è già in corso: attendi che finisca",
);

export function startSiteJob(
  kind: SiteJobKind,
  domain: string,
  steps: JobStep[],
): { ok: true; jobId: string } | { ok: false; error: string } {
  return siteJobs.start(
    {
      id: randomUUID(),
      kind,
      domain,
      state: "running",
      log: "",
      startedAt: new Date().toISOString(),
      finishedAt: null,
      error: null,
    },
    steps,
  );
}
