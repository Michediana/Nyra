import { execFile } from "node:child_process";
import type {
  FirewallRuleAddOperation,
  FsCopyOperation,
  FsDeleteOperation,
  FsListOperation,
  FsListResult,
  FsMkdirOperation,
  FsMoveOperation,
  FsReadOperation,
  FsReadResult,
  FsRenameOperation,
  FsWriteOperation,
  ServiceRestartOperation,
  UserCreateOperation,
} from "@nyra/protocol";
import { unixAdapter } from "./unix-adapter.js";
import { windowsAdapter } from "./windows-adapter.js";

export type AdapterOutcome<T = unknown> =
  | { ok: true; result: T }
  | { ok: false; error: string };

export type CommandOutcome = AdapterOutcome<{ stdout: string }>;

/**
 * Confine tra le operazioni tipate del protocollo e l'OS sottostante.
 * Ogni piattaforma supportata fornisce la propria implementazione; l'agent
 * non invoca mai binari di sistema al di fuori di un adapter.
 */
export interface AgentAdapter {
  /** Nome leggibile, loggato all'avvio dell'agent. */
  readonly platform: string;
  restartService(operation: ServiceRestartOperation): Promise<CommandOutcome>;
  createUser(operation: UserCreateOperation): Promise<CommandOutcome>;
  addFirewallRule(operation: FirewallRuleAddOperation): Promise<CommandOutcome>;
  listFiles(operation: FsListOperation): Promise<AdapterOutcome<FsListResult>>;
  makeDirectory(operation: FsMkdirOperation): Promise<AdapterOutcome<null>>;
  renameEntry(operation: FsRenameOperation): Promise<AdapterOutcome<null>>;
  deleteEntry(operation: FsDeleteOperation): Promise<AdapterOutcome<null>>;
  readFile(operation: FsReadOperation): Promise<AdapterOutcome<FsReadResult>>;
  writeFile(operation: FsWriteOperation): Promise<AdapterOutcome<null>>;
  copyEntry(operation: FsCopyOperation): Promise<AdapterOutcome<null>>;
  moveEntry(operation: FsMoveOperation): Promise<AdapterOutcome<null>>;
}

export function createAgentAdapter(
  platform: NodeJS.Platform = process.platform,
): AgentAdapter {
  return platform === "win32" ? windowsAdapter : unixAdapter;
}

/** Wrapper condiviso su execFile: nessuna shell coinvolta, argomenti passati
 * come array, così i valori del payload (già validati da Zod) non possono
 * essere reinterpretati come sintassi di shell. */
export function runCommand(binary: string, args: string[]): Promise<CommandOutcome> {
  return new Promise((resolve) => {
    execFile(binary, args, (error, stdout, stderr) => {
      if (error) {
        resolve({ ok: false, error: stderr.trim() || error.message });
        return;
      }
      resolve({ ok: true, result: { stdout: stdout.trim() } });
    });
  });
}

export function notImplemented(operationType: string, platform: string): { ok: false; error: string } {
  return { ok: false, error: `${operationType} not implemented on ${platform}` };
}
