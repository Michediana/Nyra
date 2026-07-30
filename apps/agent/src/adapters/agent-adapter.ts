import { execFile } from "node:child_process";
import type {
  ComposeListResult,
  ComposeReadResult,
  DbInstancesOperation,
  DbInstancesResult,
  DockerComposeActionOperation,
  DockerComposeDeleteOperation,
  DockerComposeListOperation,
  DockerComposeReadOperation,
  DockerComposeWriteOperation,
  DockerContainerActionOperation,
  DockerContainerListOperation,
  DockerContainerListResult,
  DockerContainerLogsOperation,
  DockerContainerLogsResult,
  DockerImageListOperation,
  DockerImageListResult,
  DockerImagePullOperation,
  DockerImageRemoveOperation,
  DockerInfoOperation,
  DockerInfoResult,
  DockerJob,
  DockerJobOperation,
  DockerJobStartResult,
  DockerNetworkCreateOperation,
  DockerNetworkListOperation,
  DockerNetworkListResult,
  DockerNetworkRemoveOperation,
  DockerStatsOperation,
  DockerStatsResult,
  DockerVolumeCreateOperation,
  DockerVolumeListOperation,
  DockerVolumeListResult,
  DockerVolumeRemoveOperation,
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
  PkgApplyOperation,
  PkgApplyResult,
  PkgJob,
  PkgJobOperation,
  PkgServiceRestartOperation,
  PkgStatusOperation,
  PkgStatusResult,
  ServiceRestartOperation,
  SiteCreateOperation,
  SiteDeleteOperation,
  SiteJob,
  SiteJobOperation,
  SiteJobStartResult,
  SiteListOperation,
  SiteListResult,
  SiteMutateResult,
  SiteSslIssueOperation,
  SiteToggleOperation,
  SiteUpdateOperation,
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
  pkgStatus(operation: PkgStatusOperation): Promise<AdapterOutcome<PkgStatusResult>>;
  pkgApply(operation: PkgApplyOperation): Promise<AdapterOutcome<PkgApplyResult>>;
  pkgJob(operation: PkgJobOperation): Promise<AdapterOutcome<PkgJob>>;
  pkgServiceRestart(operation: PkgServiceRestartOperation): Promise<AdapterOutcome<null>>;
  dbInstances(operation: DbInstancesOperation): Promise<AdapterOutcome<DbInstancesResult>>;
  dockerInfo(operation: DockerInfoOperation): Promise<AdapterOutcome<DockerInfoResult>>;
  dockerContainerList(
    operation: DockerContainerListOperation,
  ): Promise<AdapterOutcome<DockerContainerListResult>>;
  dockerContainerAction(
    operation: DockerContainerActionOperation,
  ): Promise<AdapterOutcome<null>>;
  dockerContainerLogs(
    operation: DockerContainerLogsOperation,
  ): Promise<AdapterOutcome<DockerContainerLogsResult>>;
  dockerImageList(
    operation: DockerImageListOperation,
  ): Promise<AdapterOutcome<DockerImageListResult>>;
  dockerImagePull(
    operation: DockerImagePullOperation,
  ): Promise<AdapterOutcome<DockerJobStartResult>>;
  dockerImageRemove(operation: DockerImageRemoveOperation): Promise<AdapterOutcome<null>>;
  dockerNetworkList(
    operation: DockerNetworkListOperation,
  ): Promise<AdapterOutcome<DockerNetworkListResult>>;
  dockerNetworkCreate(operation: DockerNetworkCreateOperation): Promise<AdapterOutcome<null>>;
  dockerNetworkRemove(operation: DockerNetworkRemoveOperation): Promise<AdapterOutcome<null>>;
  dockerStats(operation: DockerStatsOperation): Promise<AdapterOutcome<DockerStatsResult>>;
  dockerVolumeList(
    operation: DockerVolumeListOperation,
  ): Promise<AdapterOutcome<DockerVolumeListResult>>;
  dockerVolumeCreate(operation: DockerVolumeCreateOperation): Promise<AdapterOutcome<null>>;
  dockerVolumeRemove(operation: DockerVolumeRemoveOperation): Promise<AdapterOutcome<null>>;
  dockerComposeList(
    operation: DockerComposeListOperation,
  ): Promise<AdapterOutcome<ComposeListResult>>;
  dockerComposeRead(
    operation: DockerComposeReadOperation,
  ): Promise<AdapterOutcome<ComposeReadResult>>;
  dockerComposeWrite(operation: DockerComposeWriteOperation): Promise<AdapterOutcome<null>>;
  dockerComposeDelete(operation: DockerComposeDeleteOperation): Promise<AdapterOutcome<null>>;
  dockerComposeAction(
    operation: DockerComposeActionOperation,
  ): Promise<AdapterOutcome<DockerJobStartResult>>;
  dockerJob(operation: DockerJobOperation): Promise<AdapterOutcome<DockerJob>>;
  siteList(operation: SiteListOperation): Promise<AdapterOutcome<SiteListResult>>;
  siteCreate(operation: SiteCreateOperation): Promise<AdapterOutcome<SiteMutateResult>>;
  siteUpdate(operation: SiteUpdateOperation): Promise<AdapterOutcome<SiteMutateResult>>;
  siteToggle(operation: SiteToggleOperation): Promise<AdapterOutcome<SiteMutateResult>>;
  siteDelete(operation: SiteDeleteOperation): Promise<AdapterOutcome<SiteMutateResult>>;
  siteSslIssue(operation: SiteSslIssueOperation): Promise<AdapterOutcome<SiteJobStartResult>>;
  siteJob(operation: SiteJobOperation): Promise<AdapterOutcome<SiteJob>>;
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
