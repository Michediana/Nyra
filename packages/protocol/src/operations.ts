import { z } from "zod";
import { AppId, PkgAction, PkgJobId, PkgJobState } from "./catalog.js";
import {
  ComposeAction,
  ComposeProjectName,
  DockerContainerAction,
  DockerImageRef,
  DockerName,
  MAX_COMPOSE_FILE_BYTES,
} from "./docker.js";
import {
  SiteAppSettings,
  SiteDatabase,
  SiteStartCommand,
  SiteConfigName,
  SiteCacheRules,
  SitePhpSettings,
  SiteDomain,
  SiteLetsencryptEmail,
  SiteComposerAction,
  SiteCronCommand,
  SiteCronId,
  SiteCronName,
  SiteCronSchedule,
  SiteStatsRange,
  SiteLaravelCommand,
  SiteLaravelEnvContent,
  SiteLaravelQueue,
  SiteLaravelTask,
  SiteLogSource,
  SiteSettings,
  SitePublicDir,
  SiteSftpPassword,
  SiteSftpUsername,
  SiteSshFingerprint,
  SiteSshKeyName,
  SiteSshPublicKey,
  SiteWafSettings,
  SiteWordPressAuto,
  SiteWordPressCommand,
  SiteWordPressDebug,
  SiteWordPressLocale,
  SiteWordPressMeasure,
  SiteWordPressPassword,
  SiteWordPressPointId,
  SiteWordPressSlug,
  SiteWordPressText,
  SiteWordPressUrl,
  SiteWordPressUsername,
} from "./sites.js";
import {
  DbBackupId,
  DbBackupRemoteSettings,
  DbBackupSourceId,
  DbExistingName,
  DbInstanceId,
  DbManagedInstanceId,
  DbNewDatabaseName,
  DbNewUsername,
  DbPassword,
} from "./db.js";
import { GitCommitId, GitId, GitRefsRequest, GitSaveRequest, GitWebhookRequest } from "./git.js";
import {
  FirewallAction,
  FirewallComment,
  FirewallPorts,
  FirewallProtocol,
  FirewallRuleId,
  FirewallSource,
  PanelPorts,
} from "./firewall.js";
import { ConfigContent, PhpExtensionName, PhpSessionStore, StackAppId, StackLogSource, StackSeries, StackServiceAction, StackSettingValues, StackVersionId } from "./stack.js";

/** Byte (decodificati) che entrano in un singolo frame: il framing ha un massimo
 * di 8 MiB e base64 gonfia di 4/3. È il limite di fs.write, usata dall'editor;
 * fs.read e fs.upload trasferiscono un file di qualsiasi dimensione a blocchi. */
export const MAX_FS_FILE_BYTES = 5 * 1024 * 1024;

const MAX_FS_CONTENT_BASE64_CHARS = Math.ceil(MAX_FS_FILE_BYTES / 3) * 4 + 4;

/** Path virtuale assoluto in stile POSIX, risolto dall'agent sotto la propria
 * root (NYRA_FS_ROOT). Niente "..", niente backslash, niente byte nulli:
 * la prima barriera contro il path traversal è qui, nello schema. */
export const FsPath = z
  .string()
  .min(1)
  .max(4096)
  .refine((value) => {
    if (!value.startsWith("/")) return false;
    if (value.includes("\0") || value.includes("\\")) return false;
    if (value === "/") return true;
    if (value.endsWith("/")) return false;
    return value
      .slice(1)
      .split("/")
      .every((segment) => segment.length > 0 && segment !== "." && segment !== "..");
  }, "invalid filesystem path");

/** Nome di una singola entry: nessun separatore, nessun riferimento relativo. */
export const FsName = z
  .string()
  .min(1)
  .max(255)
  .refine(
    (value) =>
      !value.includes("/") &&
      !value.includes("\\") &&
      !value.includes("\0") &&
      value !== "." &&
      value !== "..",
    "invalid entry name",
  );

export const FsEntry = z.object({
  name: z.string(),
  type: z.enum(["directory", "file", "symlink", "other"]),
  size: z.number().nullable(),
  modifiedAt: z.string(),
  permissions: z.string(),
  /** Nomi, o numeri se l'utente non esiste più; null se non si conoscono. */
  owner: z.string().nullable(),
  group: z.string().nullable(),
});

export const FsListResult = z.object({
  entries: z.array(FsEntry),
  /** Ciò che si elimina da questa cartella può andare nel cestino. */
  trash: z.boolean(),
});

export const FsReadResult = z.object({
  name: z.string(),
  /** Dimensione del file intero, non del blocco. */
  sizeBytes: z.number(),
  contentBase64: z.string(),
});

const FsListOperation = z.object({
  type: z.literal("fs.list"),
  payload: z.object({
    path: FsPath,
  }),
});

const FsMkdirOperation = z.object({
  type: z.literal("fs.mkdir"),
  payload: z.object({
    path: FsPath,
    name: FsName,
  }),
});

const FsRenameOperation = z.object({
  type: z.literal("fs.rename"),
  payload: z.object({
    path: FsPath,
    newName: FsName,
  }),
});

const FsDeleteOperation = z.object({
  type: z.literal("fs.delete"),
  payload: z.object({
    path: FsPath,
    /** Anche il contenuto delle cartelle: la risposta contiene un jobId. */
    recursive: z.boolean().default(false),
  }),
});

const FsReadOperation = z.object({
  type: z.literal("fs.read"),
  payload: z.object({
    path: FsPath,
    offset: z.number().int().min(0).default(0),
  }),
});

const FsUploadId = z.string().regex(/^[A-Za-z0-9]{16,64}$/);
/** Sottocartelle di `path`, dalla più esterna. */
const FsFolder = z.array(FsName).max(256).default([]);

/** Un blocco di un file. Il file compare con il suo nome solo dopo l'ultimo.
 * Il contenuto non è nel JSON, dove costerebbe molto più tempo e memoria: arriva
 * così com'è nel frame subito successivo, che c'è sempre, anche vuoto. */
const FsUploadOperation = z.object({
  type: z.literal("fs.upload"),
  payload: z.object({
    path: FsPath,
    folder: FsFolder,
    /** Se manca vengono create solo le cartelle. */
    name: FsName.optional(),
    uploadId: FsUploadId,
    offset: z.number().int().min(0),
    sizeBytes: z.number().int().min(0),
  }),
});

const FsUploadCancelOperation = z.object({
  type: z.literal("fs.upload.cancel"),
  payload: z.object({ path: FsPath, folder: FsFolder, uploadId: FsUploadId }),
});

const FsCopyOperation = z.object({
  type: z.literal("fs.copy"),
  payload: z.object({
    source: FsPath,
    destinationDir: FsPath,
  }),
});

const FsMoveOperation = z.object({
  type: z.literal("fs.move"),
  payload: z.object({
    source: FsPath,
    destinationDir: FsPath,
  }),
});

/** Estrae un archivio (zip, 7z, rar, tar anche compresso, gz…) nella cartella in
 * cui si trova. Risponde con un job. */
const FsExtractOperation = z.object({
  type: z.literal("fs.extract"),
  payload: z.object({
    path: FsPath,
    /** false: se qualche file esiste già non estrae nulla e lo elenca nel job. */
    overwrite: z.boolean().default(false),
  }),
});

/** Crea un archivio in `path` con alcune delle sue voci. Risponde con un job. */
const FsCompressOperation = z.object({
  type: z.literal("fs.compress"),
  payload: z.object({
    path: FsPath,
    names: z.array(FsName).min(1).max(10_000),
    /** Nome dell'archivio, estensione compresa. */
    name: FsName,
    format: z.enum(["zip", "tar.gz"]),
  }),
});

/** Somma i file di una cartella; dopo 25 secondi risponde con quanto contato. */
const FsSizeOperation = z.object({
  type: z.literal("fs.size"),
  payload: z.object({ path: FsPath }),
});

export const FsSizeResult = z.object({
  sizeBytes: z.number(),
  complete: z.boolean(),
});

/** I nove permessi rwx: gli altri bit (setuid, sticky…) restano come sono. */
const FsMode = z.string().regex(/^[0-7]{3}$/);
const FsAccount = z.string().regex(/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}\$?$/);

/** Cambia permessi e proprietario di alcune voci di `path`. Ciò che manca resta
 * com'è. Il proprietario lo cambiano solo gli admin. Risponde con un job. */
const FsPermissionsOperation = z.object({
  type: z.literal("fs.permissions"),
  payload: z.object({
    path: FsPath,
    names: z.array(FsName).min(1).max(10_000),
    folderMode: FsMode.optional(),
    fileMode: FsMode.optional(),
    /** Nome o numero. */
    owner: FsAccount.optional(),
    group: FsAccount.optional(),
    /** Anche tutto il contenuto delle cartelle. */
    recursive: z.boolean().default(false),
  }),
});

const FsAccountsOperation = z.object({
  type: z.literal("fs.accounts"),
  payload: z.object({ path: FsPath }),
});

export const FsAccountsResult = z.object({
  users: z.array(z.string()),
  groups: z.array(z.string()),
  /** A chi dovrebbe appartenere `path`, se è dentro un sito con un suo utente. */
  site: z.object({ owner: z.string(), group: z.string() }).nullable(),
});

const FsTrashId = z.string().regex(/^[A-Z2-7]{26}$/);

/** Sposta nel cestino. fs.delete invece elimina definitivamente. */
const FsTrashOperation = z.object({
  type: z.literal("fs.trash"),
  payload: z.object({ path: FsPath }),
});

const FsTrashListOperation = z.object({
  type: z.literal("fs.trash.list"),
  payload: z.object({}),
});

export const FsTrashListResult = z.object({
  /** I più recenti: count li conta tutti. */
  items: z.array(
    z.object({
      id: FsTrashId,
      /** Da dove viene. */
      path: z.string(),
      type: FsEntry.shape.type,
      size: z.number().nullable(),
      deletedAt: z.string(),
      deletedBy: z.string(),
    }),
  ),
  count: z.number(),
  sizeBytes: z.number(),
  /** Dopo quanti giorni si elimina da solo; 0: mai. */
  days: z.number(),
});

/** Con "ask", se il nome è già occupato non fa nulla e risponde path: null. Con
 * "replace" ciò che c'è ora va nel cestino. */
const FsTrashRestoreOperation = z.object({
  type: z.literal("fs.trash.restore"),
  payload: z.object({
    id: FsTrashId,
    onConflict: z.enum(["ask", "rename", "replace"]),
  }),
});

/** Elimina definitivamente. Risponde con un job. */
const FsTrashDeleteOperation = z.object({
  type: z.literal("fs.trash.delete"),
  payload: z.object({ ids: z.array(FsTrashId).min(1).max(10_000) }),
});

const FsTrashSettingsOperation = z.object({
  type: z.literal("fs.trash.settings"),
  payload: z.object({ days: z.number().int().min(0).max(3650) }),
});

const FsJobOperation = z.object({
  type: z.literal("fs.job"),
  payload: z.object({ jobId: PkgJobId }),
});

export const FsJob = z.object({
  id: PkgJobId,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
  /** Solo per le estrazioni: i primi file che esistono già, per cui non è stato
   * estratto nulla; conflictCount li conta tutti. */
  conflicts: z.array(z.string()),
  conflictCount: z.number(),
});
export type FsJob = z.infer<typeof FsJob>;

const FsWriteOperation = z.object({
  type: z.literal("fs.write"),
  payload: z.object({
    path: FsPath,
    name: FsName,
    contentBase64: z.string().max(MAX_FS_CONTENT_BASE64_CHARS),
  }),
});

const ServiceRestartOperation = z.object({
  type: z.literal("service.restart"),
  payload: z.object({
    service: z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$/),
  }),
});

const UserCreateOperation = z.object({
  type: z.literal("user.create"),
  payload: z.object({
    username: z.string().regex(/^[a-z_][a-z0-9_-]{0,31}$/),
    shell: z.string().optional(),
  }),
});

const FirewallStatusOperation = z.object({
  type: z.literal("firewall.status"),
  payload: z.object({ panelPorts: PanelPorts }),
});

/** Apre SSH, 80 e 443 e blocca il resto. Come ogni modifica che può togliere un
 * accesso va confermata (firewall.confirm), altrimenti dopo un minuto si torna indietro. */
const FirewallEnableOperation = z.object({
  type: z.literal("firewall.enable"),
  payload: z.object({ panelPorts: PanelPorts }),
});

const FirewallDisableOperation = z.object({
  type: z.literal("firewall.disable"),
  payload: z.object({ panelPorts: PanelPorts }),
});

const FirewallRuleAddOperation = z.object({
  type: z.literal("firewall.rule.add"),
  payload: z.object({
    panelPorts: PanelPorts,
    action: FirewallAction,
    protocol: FirewallProtocol,
    ports: FirewallPorts.optional(),
    source: FirewallSource.optional(),
    comment: FirewallComment.optional(),
  }),
});

const FirewallRuleRemoveOperation = z.object({
  type: z.literal("firewall.rule.remove"),
  payload: z.object({ panelPorts: PanelPorts, id: FirewallRuleId }),
});

/** Applica le regole anche alle porte pubblicate dai container Docker. */
const FirewallDockerOperation = z.object({
  type: z.literal("firewall.docker"),
  payload: z.object({ panelPorts: PanelPorts, enabled: z.boolean() }),
});

const FirewallConfirmOperation = z.object({
  type: z.literal("firewall.confirm"),
  payload: z.object({}),
});

const FirewallCancelOperation = z.object({
  type: z.literal("firewall.cancel"),
  payload: z.object({}),
});

/** La manda il server quando parte, per tenere aperta la propria porta. */
const FirewallProtectOperation = z.object({
  type: z.literal("firewall.protect"),
  payload: z.object({ panelPorts: PanelPorts }),
});

const FirewallInstallOperation = z.object({
  type: z.literal("firewall.install"),
  payload: z.object({}),
});

const FirewallJobOperation = z.object({
  type: z.literal("firewall.job"),
  payload: z.object({ jobId: PkgJobId }),
});

/** Verifica ACME (HTTP-01) del dominio del pannello: il certificato lo chiede il
 * server, che non può usare la porta 80. */
const PanelChallengePublishOperation = z.object({
  type: z.literal("panel.challenge.publish"),
  payload: z.object({
    domain: SiteDomain,
    token: z.string().regex(/^[A-Za-z0-9_-]{16,256}$/, "invalid token"),
    response: z.string().regex(/^[A-Za-z0-9_-]{16,256}\.[A-Za-z0-9_-]{43}$/, "invalid response"),
  }),
});

const PanelChallengeClearOperation = z.object({
  type: z.literal("panel.challenge.clear"),
  payload: z.object({}),
});

/** Aggiornamento di Nyra: la versione la decide l'agent, non il browser. */
const NyraUpdateOperation = z.object({
  type: z.literal("nyra.update"),
  payload: z.object({}),
});

const NyraUpdateCheckOperation = z.object({
  type: z.literal("nyra.update.check"),
  payload: z.object({}),
});

const NyraUpdateInstallOperation = z.object({
  type: z.literal("nyra.update.install"),
  payload: z.object({}),
});

const NyraUpdateJobOperation = z.object({
  type: z.literal("nyra.update.job"),
  payload: z.object({ jobId: PkgJobId }),
});

/** Aggiornamenti del sistema operativo: apt upgrade, senza parametri dal browser. */
const SystemUpdatesOperation = z.object({
  type: z.literal("system.updates"),
  payload: z.object({}),
});

const SystemUpdatesCheckOperation = z.object({
  type: z.literal("system.updates.check"),
  payload: z.object({}),
});

const SystemUpdatesInstallOperation = z.object({
  type: z.literal("system.updates.install"),
  payload: z.object({}),
});

const SystemUpdatesJobOperation = z.object({
  type: z.literal("system.updates.job"),
  payload: z.object({ jobId: PkgJobId }),
});

const SystemRebootOperation = z.object({
  type: z.literal("system.reboot"),
  payload: z.object({}),
});

const PkgStatusOperation = z.object({
  type: z.literal("pkg.status"),
  payload: z.object({}),
});

/** Installazione/aggiornamento/rimozione: partono come job asincrono
 * nell'agent (apt può impiegare minuti) e restituiscono subito un jobId. */
const PkgApplyOperation = z.object({
  type: z.literal("pkg.apply"),
  payload: z.object({
    appId: AppId,
    action: PkgAction,
  }),
});

const PkgJobOperation = z.object({
  type: z.literal("pkg.job"),
  payload: z.object({
    jobId: PkgJobId,
  }),
});

/** Riavvio del servizio di un'app di catalogo: passa dal gestore pacchetti
 * perché il meccanismo dipende dalla piattaforma (systemctl su Linux,
 * brew services su macOS). */
const PkgServiceRestartOperation = z.object({
  type: z.literal("pkg.service.restart"),
  payload: z.object({
    appId: AppId,
  }),
});

const StackListOperation = z.object({
  type: z.literal("stack.list"),
  payload: z.object({}),
});

/** Avvia subito la ricerca di aggiornamenti: l'esito arriva da stack.list. */
const StackCheckOperation = z.object({
  type: z.literal("stack.check"),
  payload: z.object({}),
});

/** Porta Composer all'ultima versione, per tutti i siti. */
const StackComposerUpgradeOperation = z.object({
  type: z.literal("stack.composer.upgrade"),
  payload: z.object({}),
});

/** Versioni installabili su questo sistema, lette dagli indici ufficiali. */
const StackVersionsOperation = z.object({
  type: z.literal("stack.versions"),
  payload: z.object({ app: StackAppId }),
});

const StackInstallOperation = z.object({
  type: z.literal("stack.install"),
  payload: z.object({ app: StackAppId, version: StackVersionId }),
});

/** Porta l'istanza della stessa serie alla versione indicata. */
const StackUpgradeOperation = z.object({
  type: z.literal("stack.upgrade"),
  payload: z.object({
    app: StackAppId,
    version: StackVersionId,
    /** Database: copia i dati e, se l'aggiornamento fallisce, li rimette. */
    copyData: z.boolean().default(true),
  }),
});

const StackRemoveOperation = z.object({
  type: z.literal("stack.remove"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    /** Elimina anche dati, configurazione e log: irreversibile. */
    deleteData: z.boolean().default(false),
  }),
});

const StackServiceOperation = z.object({
  type: z.literal("stack.service"),
  payload: z.object({ app: StackAppId, series: StackSeries, action: StackServiceAction }),
});

const StackStatusOperation = z.object({
  type: z.literal("stack.status"),
  payload: z.object({ app: StackAppId, series: StackSeries }),
});

const StackLogsOperation = z.object({
  type: z.literal("stack.logs"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    source: StackLogSource,
    tail: z.number().int().min(1).max(5000).default(200),
  }),
});

/** I file di configurazione dell'app, con il loro contenuto. */
const StackConfigReadOperation = z.object({
  type: z.literal("stack.config.read"),
  payload: z.object({ app: StackAppId, series: StackSeries }),
});

/** Verifica la nuova configurazione e la attiva; se l'app non la accetta torna
 * quella di prima. I database si riavviano. Job (stack.job). */
const StackConfigWriteOperation = z.object({
  type: z.literal("stack.config.write"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    name: z.string().regex(/^[a-z][a-z_-]{0,30}\.(conf|cnf|ini)$/, "invalid file name"),
    content: ConfigContent,
    version: z.string().max(128),
  }),
});

/** Le impostazioni più usate di un'app, lette dal suo file di configurazione. */
const StackSettingsOperation = z.object({
  type: z.literal("stack.settings"),
  payload: z.object({ app: StackAppId, series: StackSeries }),
});

/** Cambia solo quelle indicate, poi fa come stack.config.write. Job (stack.job). */
const StackSettingsWriteOperation = z.object({
  type: z.literal("stack.settings.write"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    values: StackSettingValues,
    version: z.string().max(128),
  }),
});

/** Stima della RAM di tutti i servizi. Con app, series e values risponde come se
 * quelle impostazioni fossero già cambiate. */
const StackMemoryOperation = z.object({
  type: z.literal("stack.memory"),
  payload: z.object({
    app: StackAppId.optional(),
    series: StackSeries.optional(),
    values: StackSettingValues.optional(),
  }),
});

/** Le estensioni di una versione di PHP. */
const StackExtensionsOperation = z.object({
  type: z.literal("stack.extensions"),
  payload: z.object({ app: StackAppId, series: StackSeries }),
});

/** Sostituisce le estensioni aggiunte a una versione di PHP, per tutti i siti che
 * la usano. Se PHP non le carica torna com'era. Job (stack.job). */
const StackExtensionsWriteOperation = z.object({
  type: z.literal("stack.extensions.write"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    extensions: z.array(PhpExtensionName).max(100),
  }),
});

/** Dove una versione di PHP tiene le sessioni dei suoi siti. */
const StackSessionsOperation = z.object({
  type: z.literal("stack.sessions"),
  payload: z.object({ app: StackAppId, series: StackSeries }),
});

/** Le sessioni aperte non si spostano: i visitatori accedono di nuovo. redis è la
 * serie, solo con store "redis". Job (stack.job). */
const StackSessionsWriteOperation = z.object({
  type: z.literal("stack.sessions.write"),
  payload: z.object({
    app: StackAppId,
    series: StackSeries,
    store: PhpSessionStore,
    redis: StackSeries.nullable().default(null),
  }),
});

const StackJobOperation = z.object({
  type: z.literal("stack.job"),
  payload: z.object({ jobId: PkgJobId }),
});

/** Elenco degli engine database installati con i rispettivi database. */
const DbInstancesOperation = z.object({
  type: z.literal("db.instances"),
  payload: z.object({}),
});

/** Con username il database è accessibile a quell'utente: nuovo se c'è anche la
 * password, altrimenti già esistente. */
const DbDatabaseCreateOperation = z.object({
  type: z.literal("db.database.create"),
  payload: z
    .object({
      instanceId: DbManagedInstanceId,
      name: DbNewDatabaseName,
      username: DbExistingName.optional(),
      password: DbPassword.optional(),
    })
    .refine((value) => value.password === undefined || DbNewUsername.safeParse(value.username).success, {
      message: "invalid username",
    }),
});

/** Parte come job (stack.job): prima salva il database. */
const DbDatabaseDeleteOperation = z.object({
  type: z.literal("db.database.delete"),
  payload: z.object({
    instanceId: DbManagedInstanceId,
    name: DbExistingName,
    backup: z.boolean().default(true),
  }),
});

const DbUserCreateOperation = z.object({
  type: z.literal("db.user.create"),
  payload: z.object({
    instanceId: DbManagedInstanceId,
    username: DbNewUsername,
    password: DbPassword,
    databases: z.array(DbExistingName).max(1000),
  }),
});

/** Cambia solo ciò che è presente. databases è l'elenco completo. */
const DbUserUpdateOperation = z.object({
  type: z.literal("db.user.update"),
  payload: z.object({
    instanceId: DbManagedInstanceId,
    username: DbExistingName,
    password: DbPassword.optional(),
    databases: z.array(DbExistingName).max(1000).optional(),
  }),
});

const DbUserDeleteOperation = z.object({
  type: z.literal("db.user.delete"),
  payload: z.object({ instanceId: DbManagedInstanceId, username: DbExistingName }),
});

const DbBackupListOperation = z.object({
  type: z.literal("db.backup.list"),
  payload: z.object({}),
});

/** Parte come job (stack.job), insieme alle installazioni. */
const DbBackupCreateOperation = z.object({
  type: z.literal("db.backup.create"),
  payload: z.object({
    instanceId: DbBackupSourceId,
    /** Se manca, tutti. Redis e i file di un sito si salvano solo interi. */
    database: z.string().min(1).max(255).optional(),
  }),
});

/** Sostituisce il database, o i file del sito, dopo averne salvato il contenuto. Job. */
const DbBackupRestoreOperation = z.object({
  type: z.literal("db.backup.restore"),
  payload: z.object({ id: DbBackupId, instanceId: DbBackupSourceId }),
});

const DbBackupDeleteOperation = z.object({
  type: z.literal("db.backup.delete"),
  payload: z.object({
    id: DbBackupId,
    /** Anche la copia fuori dal server. */
    remote: z.boolean().default(false),
  }),
});

const DbBackupReadOperation = z.object({
  type: z.literal("db.backup.read"),
  payload: z.object({ id: DbBackupId, offset: z.number().int().min(0).default(0) }),
});

const DbBackupScheduleOperation = z.object({
  type: z.literal("db.backup.schedule"),
  payload: z.object({
    instanceId: DbBackupSourceId,
    enabled: z.boolean(),
    hour: z.number().int().min(0).max(23),
    keep: z.number().int().min(1).max(365),
  }),
});

/** Riporta sul server un backup che è solo fuori. Job (db.backup.job). */
const DbBackupFetchOperation = z.object({
  type: z.literal("db.backup.fetch"),
  payload: z.object({ id: DbBackupId }),
});

const DbBackupJobOperation = z.object({
  type: z.literal("db.backup.job"),
  payload: z.object({ jobId: z.string().min(1).max(64) }),
});

/** Prova la destinazione, la salva e comincia a copiare. */
const DbBackupRemoteSetOperation = z.object({
  type: z.literal("db.backup.remote.set"),
  payload: DbBackupRemoteSettings,
});

const DbBackupRemoteRemoveOperation = z.object({
  type: z.literal("db.backup.remote.remove"),
  payload: z.object({}),
});

/** Chiave pubblica con cui Nyra entra nei server SFTP. */
const DbBackupRemoteKeyOperation = z.object({
  type: z.literal("db.backup.remote.key"),
  payload: z.object({}),
});

/** Copia subito ciò che manca. Job (db.backup.job). */
const DbBackupRemoteSyncOperation = z.object({
  type: z.literal("db.backup.remote.sync"),
  payload: z.object({}),
});

const DockerInfoOperation = z.object({
  type: z.literal("docker.info"),
  payload: z.object({}),
});

const DockerContainerListOperation = z.object({
  type: z.literal("docker.container.list"),
  payload: z.object({}),
});

const DockerContainerActionOperation = z.object({
  type: z.literal("docker.container.action"),
  payload: z.object({
    id: DockerName,
    action: DockerContainerAction,
  }),
});

const DockerContainerLogsOperation = z.object({
  type: z.literal("docker.container.logs"),
  payload: z.object({
    id: DockerName,
    tail: z.number().int().min(1).max(5000).default(200),
  }),
});

const DockerImageListOperation = z.object({
  type: z.literal("docker.image.list"),
  payload: z.object({}),
});

/** Il pull può richiedere minuti: parte come job asincrono (docker.job). */
const DockerImagePullOperation = z.object({
  type: z.literal("docker.image.pull"),
  payload: z.object({
    reference: DockerImageRef,
  }),
});

const DockerImageRemoveOperation = z.object({
  type: z.literal("docker.image.remove"),
  payload: z.object({
    reference: DockerImageRef,
  }),
});

const DockerNetworkListOperation = z.object({
  type: z.literal("docker.network.list"),
  payload: z.object({}),
});

const DockerNetworkCreateOperation = z.object({
  type: z.literal("docker.network.create"),
  payload: z.object({
    name: DockerName,
  }),
});

const DockerNetworkRemoveOperation = z.object({
  type: z.literal("docker.network.remove"),
  payload: z.object({
    name: DockerName,
  }),
});

/** Statistiche istantanee (cpu/ram) dei container in esecuzione. */
const DockerStatsOperation = z.object({
  type: z.literal("docker.stats"),
  payload: z.object({}),
});

const DockerVolumeListOperation = z.object({
  type: z.literal("docker.volume.list"),
  payload: z.object({}),
});

const DockerVolumeCreateOperation = z.object({
  type: z.literal("docker.volume.create"),
  payload: z.object({
    name: DockerName,
  }),
});

const DockerVolumeRemoveOperation = z.object({
  type: z.literal("docker.volume.remove"),
  payload: z.object({
    name: DockerName,
  }),
});

const DockerComposeListOperation = z.object({
  type: z.literal("docker.compose.list"),
  payload: z.object({}),
});

const DockerComposeReadOperation = z.object({
  type: z.literal("docker.compose.read"),
  payload: z.object({
    name: ComposeProjectName,
  }),
});

const DockerComposeWriteOperation = z.object({
  type: z.literal("docker.compose.write"),
  payload: z.object({
    name: ComposeProjectName,
    content: z.string().min(1).max(MAX_COMPOSE_FILE_BYTES),
  }),
});

const DockerComposeDeleteOperation = z.object({
  type: z.literal("docker.compose.delete"),
  payload: z.object({
    name: ComposeProjectName,
  }),
});

/** up/down/restart/pull di un progetto compose: job asincrono (docker.job). */
const DockerComposeActionOperation = z.object({
  type: z.literal("docker.compose.action"),
  payload: z.object({
    name: ComposeProjectName,
    action: ComposeAction,
  }),
});

const SiteListOperation = z.object({
  type: z.literal("site.list"),
  payload: z.object({}),
});

const SiteCreateOperation = z.object({
  type: z.literal("site.create"),
  payload: SiteSettings,
});

/** Aggiorna le impostazioni di un sito esistente (il dominio lo identifica);
 * l'agent rigenera il vhost nginx e lo ricarica. */
const SiteUpdateOperation = z.object({
  type: z.literal("site.update"),
  payload: SiteSettings,
});

/** Riattiva o sospende il sito: da sospeso si fermano traffico, PHP, app e attività
 * pianificate, e nginx risponde 503 con una pagina di sospensione. */
const SiteToggleOperation = z.object({
  type: z.literal("site.toggle"),
  payload: z.object({
    domain: SiteDomain,
    enabled: z.boolean(),
  }),
});

/** Rimuove il sito dal pannello. I database collegati restano: si eliminano con
 * db.database.delete. */
const SiteDeleteOperation = z.object({
  type: z.literal("site.delete"),
  payload: z.object({
    domain: SiteDomain,
    /** Elimina anche la document root: irreversibile. */
    deleteFiles: z.boolean().default(false),
  }),
});

/** Segna un database esistente come usato dal sito: non tocca né l'uno né l'altro. */
const SiteDatabaseLinkOperation = z.object({
  type: z.literal("site.database.link"),
  payload: SiteDatabase.extend({ domain: SiteDomain }),
});

/** Toglie il collegamento; il database resta. */
const SiteDatabaseUnlinkOperation = z.object({
  type: z.literal("site.database.unlink"),
  payload: SiteDatabase.extend({ domain: SiteDomain }),
});

/** Riavvia l'app di un sito Node.js o il FrankenPHP di un sito PHP, ad esempio dopo averne cambiato i file.
 * Un'app Node.js non si interrompe: riceve i visitatori la copia nuova, quando risponde. */
const SiteAppRestartOperation = z.object({
  type: z.literal("site.app.restart"),
  payload: z.object({
    domain: SiteDomain,
  }),
});

const SiteAppStatusOperation = z.object({
  type: z.literal("site.app.status"),
  payload: z.object({ domain: SiteDomain }),
});

/** Accende o ferma l'app; il sito resta attivo e intanto risponde un errore. */
const SiteAppPowerOperation = z.object({
  type: z.literal("site.app.power"),
  payload: z.object({ domain: SiteDomain, running: z.boolean() }),
});

/** Impostazioni e variabili d'ambiente: possono contenere password. */
const SiteAppReadOperation = z.object({
  type: z.literal("site.app.read"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteAppWriteOperation = z.object({
  type: z.literal("site.app.write"),
  payload: SiteAppSettings.extend({ domain: SiteDomain }),
});

/** Installa le dipendenze, compila e riavvia l'app. Job (site.job). */
const SiteAppPrepareOperation = z.object({
  type: z.literal("site.app.prepare"),
  payload: z.object({
    domain: SiteDomain,
    install: z.boolean(),
    build: z.boolean(),
    /** Nuovo comando di avvio; null per tenere quello che c'è. */
    startCommand: SiteStartCommand.nullable().default(null),
  }),
});

const SiteAppLogsOperation = z.object({
  type: z.literal("site.app.logs"),
  payload: z.object({
    domain: SiteDomain,
    tail: z.number().int().min(1).max(5000).default(200),
  }),
});

const SiteLogsOperation = z.object({
  type: z.literal("site.logs"),
  payload: z.object({
    domain: SiteDomain,
    source: SiteLogSource,
    tail: z.number().int().min(1).max(5000).default(200),
  }),
});

/**
 * Una shell nella cartella del sito, con il suo utente. Dopo la risposta la
 * connessione è dedicata: verso l'agent frame JSON (input, resize), indietro
 * l'output così com'è, senza frame.
 */
const SiteTerminalOperation = z.object({
  type: z.literal("site.terminal"),
  payload: z.object({ domain: SiteDomain }),
});

/** I progetti Composer di un sito PHP. */
const SiteComposerGetOperation = z.object({
  type: z.literal("site.composer.get"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteComposerRunOperation = z.object({
  type: z.literal("site.composer.run"),
  payload: z.object({
    domain: SiteDomain,
    /** Cartella del composer.json, vuota per quella del sito. */
    path: SitePublicDir.default(""),
    action: SiteComposerAction,
    /** Installa anche i pacchetti di sviluppo. */
    dev: z.boolean().default(false),
  }),
});

const SiteComposerJobOperation = z.object({
  type: z.literal("site.composer.job"),
  payload: z.object({ jobId: PkgJobId }),
});

/** Stato del progetto Laravel di un sito PHP. */
const SiteLaravelGetOperation = z.object({
  type: z.literal("site.laravel.get"),
  payload: z.object({ domain: SiteDomain }),
});

/** Un comando Artisan, o la compilazione di CSS e JavaScript. */
const SiteLaravelRunOperation = z.object({
  type: z.literal("site.laravel.run"),
  payload: z.object({
    domain: SiteDomain,
    task: SiteLaravelTask,
    /** Solo per artisan. */
    command: SiteLaravelCommand.default(""),
  }),
});

const SiteLaravelJobOperation = z.object({
  type: z.literal("site.laravel.job"),
  payload: z.object({ jobId: PkgJobId }),
});

const SiteLaravelCancelOperation = z.object({
  type: z.literal("site.laravel.cancel"),
  payload: z.object({ jobId: PkgJobId }),
});

const SiteLaravelCommandsOperation = z.object({
  type: z.literal("site.laravel.commands"),
  payload: z.object({ domain: SiteDomain }),
});

/** Le attività scritte nel codice, come le mostra schedule:list. */
const SiteLaravelScheduleOperation = z.object({
  type: z.literal("site.laravel.schedule"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteLaravelFailedOperation = z.object({
  type: z.literal("site.laravel.failed"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteLaravelFailedRunOperation = z.object({
  type: z.literal("site.laravel.failed.run"),
  payload: z.object({
    domain: SiteDomain,
    action: z.enum(["retry", "forget", "retry-all", "flush"]),
    ids: z.array(z.string().regex(/^[A-Za-z0-9][A-Za-z0-9-]{0,63}$/, "invalid job id")).max(100).default([]),
  }),
});

const SiteLaravelMaintenanceOperation = z.object({
  type: z.literal("site.laravel.maintenance"),
  payload: z.object({ domain: SiteDomain, enabled: z.boolean() }),
});

const SiteLaravelEnvReadOperation = z.object({
  type: z.literal("site.laravel.env.read"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteLaravelEnvWriteOperation = z.object({
  type: z.literal("site.laravel.env.write"),
  payload: z.object({ domain: SiteDomain, content: SiteLaravelEnvContent, revision: z.string().max(64) }),
});

/** Accende o spegne attività pianificate e code. */
const SiteLaravelWriteOperation = z.object({
  type: z.literal("site.laravel.write"),
  payload: z.object({ domain: SiteDomain, scheduler: z.boolean(), queue: SiteLaravelQueue }),
});

const SiteLaravelLogsOperation = z.object({
  type: z.literal("site.laravel.logs"),
  payload: z.object({
    domain: SiteDomain,
    source: z.enum(["app", "scheduler", "queue"]),
    /** Uno di quelli in storage/logs; senza, il più recente. */
    file: z.string().max(255).regex(/^[A-Za-z0-9_-][A-Za-z0-9_.-]*\.log$/, "invalid log file").optional(),
    tail: z.number().int().min(1).max(5000).default(200),
  }),
});

// WordPress: un sito PHP gestito con WP-CLI.

/** Tutti i WordPress dei siti, con gli aggiornamenti trovati. */
const SiteWordPressListOperation = z.object({
  type: z.literal("site.wordpress.list"),
  payload: z.object({}),
});

/** refresh cerca subito gli aggiornamenti. */
const SiteWordPressGetOperation = z.object({
  type: z.literal("site.wordpress.get"),
  payload: z.object({ domain: SiteDomain, refresh: z.boolean().default(false) }),
});

const SiteWordPressJobOperation = z.object({
  type: z.literal("site.wordpress.job"),
  payload: z.object({ jobId: PkgJobId }),
});

const SiteWordPressCancelOperation = z.object({
  type: z.literal("site.wordpress.cancel"),
  payload: z.object({ jobId: PkgJobId }),
});

/** In un sito vuoto, con un database nuovo. */
const SiteWordPressInstallOperation = z.object({
  type: z.literal("site.wordpress.install"),
  payload: z.object({
    domain: SiteDomain,
    instanceId: DbManagedInstanceId,
    title: SiteWordPressText,
    username: SiteWordPressUsername,
    password: SiteWordPressPassword,
    email: SiteLetsencryptEmail,
    locale: SiteWordPressLocale.default("it_IT"),
  }),
});

/** Può eseguire qualsiasi codice: solo admin. */
const SiteWordPressRunOperation = z.object({
  type: z.literal("site.wordpress.run"),
  payload: z.object({ domain: SiteDomain, command: SiteWordPressCommand }),
});

const SiteWordPressUpdateOperation = z.object({
  type: z.literal("site.wordpress.update"),
  payload: z.object({
    domain: SiteDomain,
    core: z.enum(["none", "minor", "all"]).default("none"),
    plugins: z.array(SiteWordPressSlug).max(300).default([]),
    themes: z.array(SiteWordPressSlug).max(300).default([]),
    /** Crea prima un punto di ripristino. */
    point: z.boolean().default(true),
    /** Controlla le pagine; con point, se si rompono torna indietro. */
    check: z.boolean().default(true),
  }),
});

/** Cerca su WordPress.org. */
const SiteWordPressSearchOperation = z.object({
  type: z.literal("site.wordpress.search"),
  payload: z.object({ domain: SiteDomain, kind: z.enum(["plugin", "theme"]), query: SiteWordPressText }),
});

const SiteWordPressExtensionOperation = z.object({
  type: z.literal("site.wordpress.extension"),
  payload: z.object({
    domain: SiteDomain,
    kind: z.enum(["plugin", "theme"]),
    action: z.enum(["install", "activate", "deactivate", "delete"]),
    slugs: z.array(SiteWordPressSlug).min(1).max(300),
    /** Solo per install. */
    activate: z.boolean().default(false),
  }),
});

/** Cambia solo ciò che riceve. */
const SiteWordPressSettingsOperation = z.object({
  type: z.literal("site.wordpress.settings"),
  payload: z.object({
    domain: SiteDomain,
    indexing: z.boolean().optional(),
    /** Un'attività di Nyra al posto di wp-cron. */
    cron: z.boolean().optional(),
    debug: SiteWordPressDebug.optional(),
    auto: SiteWordPressAuto.optional(),
  }),
});

const SiteWordPressMaintenanceOperation = z.object({
  type: z.literal("site.wordpress.maintenance"),
  payload: z.object({ domain: SiteDomain, enabled: z.boolean() }),
});

/** Un indirizzo per entrare una volta sola. */
const SiteWordPressLoginOperation = z.object({
  type: z.literal("site.wordpress.login"),
  payload: z.object({ domain: SiteDomain, user: z.number().int().min(1).optional() }),
});

const SiteWordPressPasswordOperation = z.object({
  type: z.literal("site.wordpress.password"),
  payload: z.object({ domain: SiteDomain, user: z.number().int().min(1), password: SiteWordPressPassword }),
});

const SiteWordPressSecurityOperation = z.object({
  type: z.literal("site.wordpress.security"),
  payload: z.object({
    domain: SiteDomain,
    apply: z.array(SiteWordPressMeasure).max(30).default([]),
    revert: z.array(SiteWordPressMeasure).max(30).default([]),
  }),
});

/** username null toglie la password. */
const SiteWordPressProtectOperation = z.object({
  type: z.literal("site.wordpress.protect"),
  payload: z.object({
    domain: SiteDomain,
    username: SiteWordPressUsername.nullable(),
    password: SiteWordPressPassword.nullable().default(null),
  }),
});

const SiteWordPressPointOperation = z.object({
  type: z.literal("site.wordpress.point"),
  payload: z.object({
    domain: SiteDomain,
    action: z.enum(["create", "restore", "delete"]),
    /** Non serve per create. */
    id: SiteWordPressPointId.optional(),
  }),
});

const SiteWordPressCopyOperation = z.object({
  type: z.literal("site.wordpress.copy"),
  payload: z.object({
    domain: SiteDomain,
    target: SiteDomain,
    /** Crea il sito di arrivo; altrimenti sostituisce file e database di uno che c'è. */
    create: z.boolean(),
    files: z.boolean().default(true),
    database: z.boolean().default(true),
  }),
});

/** Cambia l'indirizzo in tutto il database. */
const SiteWordPressMoveOperation = z.object({
  type: z.literal("site.wordpress.move"),
  payload: z.object({ domain: SiteDomain, url: SiteWordPressUrl }),
});

/** repair rimette i file originali di WordPress: solo admin. */
const SiteWordPressVerifyOperation = z.object({
  type: z.literal("site.wordpress.verify"),
  payload: z.object({ domain: SiteDomain, repair: z.boolean().default(false) }),
});

/** Il log di debug. */
const SiteWordPressLogsOperation = z.object({
  type: z.literal("site.wordpress.logs"),
  payload: z.object({ domain: SiteDomain, tail: z.number().int().min(1).max(2000).default(300) }),
});

/** Le attività pianificate di un sito, scritte come in un crontab. */
const SiteCronListOperation = z.object({
  type: z.literal("site.cron.list"),
  payload: z.object({ domain: SiteDomain }),
});

/** Senza id ne crea una. */
const SiteCronSaveOperation = z.object({
  type: z.literal("site.cron.save"),
  payload: z.object({
    domain: SiteDomain,
    id: SiteCronId.optional(),
    name: SiteCronName,
    schedule: SiteCronSchedule,
    command: SiteCronCommand,
    enabled: z.boolean(),
  }),
});

const SiteCronDeleteOperation = z.object({
  type: z.literal("site.cron.delete"),
  payload: z.object({ domain: SiteDomain, id: SiteCronId }),
});

/** La avvia subito, o la interrompe. */
const SiteCronRunOperation = z.object({
  type: z.literal("site.cron.run"),
  payload: z.object({ domain: SiteDomain, id: SiteCronId, running: z.boolean() }),
});

const SiteCronLogsOperation = z.object({
  type: z.literal("site.cron.logs"),
  payload: z.object({ domain: SiteDomain, id: SiteCronId, tail: z.number().int().min(1).max(5000).default(200) }),
});

/** Gli ultimi minuti di traffico e risorse. Il pannello la ripete ogni due secondi. */
const SiteStatsLiveOperation = z.object({
  type: z.literal("site.stats.live"),
  payload: z.object({ domain: SiteDomain }),
});

/** Quanto usa ogni sito nell'ultimo minuto, per l'elenco dei siti. */
const SiteStatsUsageOperation = z.object({
  type: z.literal("site.stats.usage"),
  payload: z.object({}),
});

const SiteStatsHistoryOperation = z.object({
  type: z.literal("site.stats.history"),
  payload: z.object({ domain: SiteDomain, range: SiteStatsRange }),
});

/** Le direttive aggiunte a mano e la configurazione che Nyra genera. */
const SiteConfigReadOperation = z.object({
  type: z.literal("site.config.read"),
  payload: z.object({ domain: SiteDomain }),
});

/** Se la configurazione risultante non è valida torna quella di prima. */
const SiteConfigWriteOperation = z.object({
  type: z.literal("site.config.write"),
  payload: z.object({ domain: SiteDomain, name: SiteConfigName, content: ConfigContent }),
});

const SitePhpReadOperation = z.object({
  type: z.literal("site.php.read"),
  payload: z.object({ domain: SiteDomain }),
});

const SitePhpWriteOperation = z.object({
  type: z.literal("site.php.write"),
  payload: z.object({ domain: SiteDomain, settings: SitePhpSettings }),
});

const SiteWafReadOperation = z.object({
  type: z.literal("site.waf.read"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteWafWriteOperation = z.object({
  type: z.literal("site.waf.write"),
  payload: z.object({ domain: SiteDomain, settings: SiteWafSettings }),
});

const SiteCacheReadOperation = z.object({
  type: z.literal("site.cache.read"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteCacheWriteOperation = z.object({
  type: z.literal("site.cache.write"),
  payload: z.object({ domain: SiteDomain, enabled: z.boolean() }),
});

/** Quante pagine serve la cache di nginx, e perché le altre no. */
const SiteCacheStatsOperation = z.object({
  type: z.literal("site.cache.stats"),
  payload: z.object({ domain: SiteDomain, range: SiteStatsRange }),
});

/** Per quanto il browser tiene immagini, stili e script. */
const SiteCacheBrowserOperation = z.object({
  type: z.literal("site.cache.browser"),
  payload: z.object({ domain: SiteDomain, enabled: z.boolean() }),
});

const SiteCacheRulesOperation = z.object({
  type: z.literal("site.cache.rules"),
  payload: z.object({ domain: SiteDomain, rules: SiteCacheRules }),
});

/** Ricarica anche OpenLiteSpeed, che così rilegge i file .htaccess. */
const SiteCacheClearOperation = z.object({
  type: z.literal("site.cache.clear"),
  payload: z.object({ domain: SiteDomain }),
});

const SiteSshGetOperation = z.object({
  type: z.literal("site.ssh.get"),
  payload: z.object({ domain: SiteDomain }),
});

/** Dà accesso SSH alla cartella del sito. Senza publicKey la coppia di chiavi la
 * crea l'agent, che restituisce quella privata una volta sola. */
const SiteSshKeyAddOperation = z.object({
  type: z.literal("site.ssh.key.add"),
  payload: z.object({
    domain: SiteDomain,
    name: SiteSshKeyName,
    publicKey: SiteSshPublicKey.nullable().default(null),
  }),
});

/** Toglie una chiave e chiude le sessioni aperte; senza più chiavi l'accesso
 * viene disattivato. */
const SiteSshKeyRemoveOperation = z.object({
  type: z.literal("site.ssh.key.remove"),
  payload: z.object({ domain: SiteDomain, fingerprint: SiteSshFingerprint }),
});

const SiteSftpListOperation = z.object({
  type: z.literal("site.sftp.list"),
  payload: z.object({ domain: SiteDomain }),
});

/** Come si entra: al massimo uno. Con generateKey la coppia la crea l'agent, che
 * restituisce la chiave privata (privateKey) una volta sola. */
const siteSftpAccess = {
  password: SiteSftpPassword.nullable().default(null),
  publicKey: SiteSshPublicKey.nullable().default(null),
  generateKey: z.boolean().default(false),
};

/** Un account che vede solo i file del sito, da un client SFTP. */
const SiteSftpCreateOperation = z.object({
  type: z.literal("site.sftp.create"),
  payload: z.object({
    domain: SiteDomain,
    username: SiteSftpUsername,
    folder: SitePublicDir,
    ftps: z.boolean().default(false),
    ...siteSftpAccess,
  }),
});

/** Senza password né chiave si entra come prima. Chiude le sessioni aperte. */
const SiteSftpUpdateOperation = z.object({
  type: z.literal("site.sftp.update"),
  payload: z.object({
    domain: SiteDomain,
    username: SiteSftpUsername,
    folder: SitePublicDir,
    enabled: z.boolean(),
    ftps: z.boolean(),
    ...siteSftpAccess,
  }),
});

const SiteSftpDeleteOperation = z.object({
  type: z.literal("site.sftp.delete"),
  payload: z.object({ domain: SiteDomain, username: SiteSftpUsername }),
});

/** Installa vsftpd dai pacchetti del sistema. Job (site.job). */
const SiteFtpsInstallOperation = z.object({
  type: z.literal("site.ftps.install"),
  payload: z.object({}),
});

/** Quale certificato mostra il server FTPS, uno solo per tutti i siti: quello di
 * un sito o, con null, quello creato da Nyra. */
const SiteFtpsCertificateOperation = z.object({
  type: z.literal("site.ftps.certificate"),
  payload: z.object({ domain: SiteDomain.nullable() }),
});

/** Le repository Git del sito, con commit, deploy e webhook ricevuti. */
const SiteGitGetOperation = z.object({
  type: z.literal("site.git.get"),
  payload: z.object({ domain: SiteDomain.nullable().default(null) }),
});

/** Installa git dai pacchetti del sistema. Job (site.job). */
const SiteGitInstallOperation = z.object({
  type: z.literal("site.git.install"),
  payload: z.object({}),
});

/** Crea una deploy key e ne restituisce la parte pubblica, da aggiungere alla
 * repository prima di collegarla. Se non viene usata scade dopo una settimana. */
const SiteGitKeyCreateOperation = z.object({
  type: z.literal("site.git.key.create"),
  payload: z.object({}),
});

/** Rami e tag di una repository: serve anche a provare l'accesso. */
const SiteGitRefsOperation = z.object({
  type: z.literal("site.git.refs"),
  payload: GitRefsRequest,
});

const SiteGitSaveOperation = z.object({
  type: z.literal("site.git.save"),
  payload: GitSaveRequest,
});

/** Scollega la repository; i file del sito restano. */
const SiteGitRemoveOperation = z.object({
  type: z.literal("site.git.remove"),
  payload: z.object({ domain: SiteDomain, id: GitId }),
});

/** Scarica e pubblica. Con commit pubblica quello, ad esempio per tornare indietro. */
const SiteGitDeployOperation = z.object({
  type: z.literal("site.git.deploy"),
  payload: z.object({
    domain: SiteDomain,
    id: GitId,
    commit: GitCommitId.nullable().default(null),
  }),
});

/** Scarica le novità senza pubblicarle. */
const SiteGitFetchOperation = z.object({
  type: z.literal("site.git.fetch"),
  payload: z.object({ domain: SiteDomain, id: GitId }),
});

const SiteGitCancelOperation = z.object({
  type: z.literal("site.git.cancel"),
  payload: z.object({ jobId: GitId }),
});

/** Stato e log di un deploy. */
const SiteGitDeploymentOperation = z.object({
  type: z.literal("site.git.deployment"),
  payload: z.object({ jobId: GitId }),
});

/** Cambia l'indirizzo del webhook: quello di prima smette di valere. */
const SiteGitWebhookResetOperation = z.object({
  type: z.literal("site.git.webhook.reset"),
  payload: z.object({ domain: SiteDomain, id: GitId }),
});

/** Notifica arrivata da GitHub e simili: la manda il server, senza un utente. */
const SiteGitWebhookOperation = z.object({
  type: z.literal("site.git.webhook"),
  payload: GitWebhookRequest,
});

/** Emissione certificato Let's Encrypt via certbot (webroot): parte come job
 * asincrono nell'agent e restituisce subito un jobId (site.job). */
const SiteSslIssueOperation = z.object({
  type: z.literal("site.ssl.issue"),
  payload: z.object({
    domain: SiteDomain,
    email: SiteLetsencryptEmail.nullable().default(null),
  }),
});

/** Il certificato della CA che firma quelli autofirmati, da installare sui dispositivi. */
const SiteCaOperation = z.object({
  type: z.literal("site.ca"),
  payload: z.object({}),
});

const SiteJobOperation = z.object({
  type: z.literal("site.job"),
  payload: z.object({
    jobId: PkgJobId,
  }),
});

const DockerJobOperation = z.object({
  type: z.literal("docker.job"),
  payload: z.object({
    jobId: PkgJobId,
  }),
});

export const Operation = z.discriminatedUnion("type", [
  ServiceRestartOperation,
  PkgStatusOperation,
  PkgApplyOperation,
  PkgJobOperation,
  PkgServiceRestartOperation,
  StackListOperation,
  StackVersionsOperation,
  StackInstallOperation,
  StackUpgradeOperation,
  StackRemoveOperation,
  StackServiceOperation,
  StackJobOperation,
  StackStatusOperation,
  StackLogsOperation,
  StackConfigReadOperation,
  StackConfigWriteOperation,
  StackSettingsOperation,
  StackSettingsWriteOperation,
  StackMemoryOperation,
  StackExtensionsOperation,
  StackExtensionsWriteOperation,
  StackSessionsOperation,
  StackSessionsWriteOperation,
  StackCheckOperation,
  StackComposerUpgradeOperation,
  DbInstancesOperation,
  DbDatabaseCreateOperation,
  DbDatabaseDeleteOperation,
  DbUserCreateOperation,
  DbUserUpdateOperation,
  DbUserDeleteOperation,
  DbBackupListOperation,
  DbBackupCreateOperation,
  DbBackupRestoreOperation,
  DbBackupDeleteOperation,
  DbBackupReadOperation,
  DbBackupScheduleOperation,
  DbBackupFetchOperation,
  DbBackupJobOperation,
  DbBackupRemoteSetOperation,
  DbBackupRemoteRemoveOperation,
  DbBackupRemoteKeyOperation,
  DbBackupRemoteSyncOperation,
  DockerInfoOperation,
  DockerContainerListOperation,
  DockerContainerActionOperation,
  DockerContainerLogsOperation,
  DockerImageListOperation,
  DockerImagePullOperation,
  DockerImageRemoveOperation,
  DockerNetworkListOperation,
  DockerNetworkCreateOperation,
  DockerNetworkRemoveOperation,
  DockerStatsOperation,
  DockerVolumeListOperation,
  DockerVolumeCreateOperation,
  DockerVolumeRemoveOperation,
  DockerComposeListOperation,
  DockerComposeReadOperation,
  DockerComposeWriteOperation,
  DockerComposeDeleteOperation,
  DockerComposeActionOperation,
  DockerJobOperation,
  SiteListOperation,
  SiteCreateOperation,
  SiteUpdateOperation,
  SiteToggleOperation,
  SiteDeleteOperation,
  SiteDatabaseLinkOperation,
  SiteDatabaseUnlinkOperation,
  SiteAppRestartOperation,
  SiteAppLogsOperation,
  SiteAppStatusOperation,
  SiteAppPowerOperation,
  SiteAppReadOperation,
  SiteAppWriteOperation,
  SiteAppPrepareOperation,
  SiteLogsOperation,
  SiteTerminalOperation,
  SiteComposerGetOperation,
  SiteComposerRunOperation,
  SiteComposerJobOperation,
  SiteLaravelGetOperation,
  SiteLaravelRunOperation,
  SiteLaravelJobOperation,
  SiteLaravelCancelOperation,
  SiteLaravelCommandsOperation,
  SiteLaravelScheduleOperation,
  SiteLaravelFailedOperation,
  SiteLaravelFailedRunOperation,
  SiteLaravelMaintenanceOperation,
  SiteLaravelEnvReadOperation,
  SiteLaravelEnvWriteOperation,
  SiteLaravelWriteOperation,
  SiteLaravelLogsOperation,
  SiteWordPressListOperation,
  SiteWordPressGetOperation,
  SiteWordPressJobOperation,
  SiteWordPressCancelOperation,
  SiteWordPressInstallOperation,
  SiteWordPressRunOperation,
  SiteWordPressUpdateOperation,
  SiteWordPressSearchOperation,
  SiteWordPressExtensionOperation,
  SiteWordPressSettingsOperation,
  SiteWordPressMaintenanceOperation,
  SiteWordPressLoginOperation,
  SiteWordPressPasswordOperation,
  SiteWordPressSecurityOperation,
  SiteWordPressProtectOperation,
  SiteWordPressPointOperation,
  SiteWordPressCopyOperation,
  SiteWordPressMoveOperation,
  SiteWordPressVerifyOperation,
  SiteWordPressLogsOperation,
  SiteCronListOperation,
  SiteCronSaveOperation,
  SiteCronDeleteOperation,
  SiteCronRunOperation,
  SiteCronLogsOperation,
  SiteStatsLiveOperation,
  SiteStatsHistoryOperation,
  SiteStatsUsageOperation,
  SiteConfigReadOperation,
  SiteConfigWriteOperation,
  SitePhpReadOperation,
  SitePhpWriteOperation,
  SiteWafReadOperation,
  SiteWafWriteOperation,
  SiteCacheReadOperation,
  SiteCacheWriteOperation,
  SiteCacheStatsOperation,
  SiteCacheBrowserOperation,
  SiteCacheRulesOperation,
  SiteCacheClearOperation,
  SiteSshGetOperation,
  SiteSshKeyAddOperation,
  SiteSshKeyRemoveOperation,
  SiteSftpListOperation,
  SiteSftpCreateOperation,
  SiteSftpUpdateOperation,
  SiteSftpDeleteOperation,
  SiteFtpsInstallOperation,
  SiteFtpsCertificateOperation,
  SiteGitGetOperation,
  SiteGitInstallOperation,
  SiteGitKeyCreateOperation,
  SiteGitRefsOperation,
  SiteGitSaveOperation,
  SiteGitRemoveOperation,
  SiteGitDeployOperation,
  SiteGitFetchOperation,
  SiteGitCancelOperation,
  SiteGitDeploymentOperation,
  SiteGitWebhookResetOperation,
  SiteGitWebhookOperation,
  SiteSslIssueOperation,
  SiteCaOperation,
  SiteJobOperation,
  UserCreateOperation,
  FirewallStatusOperation,
  FirewallEnableOperation,
  FirewallDisableOperation,
  FirewallRuleAddOperation,
  FirewallRuleRemoveOperation,
  FirewallDockerOperation,
  FirewallConfirmOperation,
  FirewallCancelOperation,
  FirewallProtectOperation,
  FirewallInstallOperation,
  FirewallJobOperation,
  PanelChallengePublishOperation,
  PanelChallengeClearOperation,
  NyraUpdateOperation,
  NyraUpdateCheckOperation,
  NyraUpdateInstallOperation,
  NyraUpdateJobOperation,
  SystemUpdatesOperation,
  SystemUpdatesCheckOperation,
  SystemUpdatesInstallOperation,
  SystemUpdatesJobOperation,
  SystemRebootOperation,
  FsListOperation,
  FsMkdirOperation,
  FsRenameOperation,
  FsDeleteOperation,
  FsReadOperation,
  FsWriteOperation,
  FsUploadOperation,
  FsUploadCancelOperation,
  FsCopyOperation,
  FsMoveOperation,
  FsExtractOperation,
  FsCompressOperation,
  FsJobOperation,
  FsSizeOperation,
  FsPermissionsOperation,
  FsAccountsOperation,
  FsTrashOperation,
  FsTrashListOperation,
  FsTrashRestoreOperation,
  FsTrashDeleteOperation,
  FsTrashSettingsOperation,
]);

export type Operation = z.infer<typeof Operation>;
export type ServiceRestartOperation = z.infer<typeof ServiceRestartOperation>;
export type PkgStatusOperation = z.infer<typeof PkgStatusOperation>;
export type PkgApplyOperation = z.infer<typeof PkgApplyOperation>;
export type PkgJobOperation = z.infer<typeof PkgJobOperation>;
export type PkgServiceRestartOperation = z.infer<typeof PkgServiceRestartOperation>;
export type StackSessionsOperation = z.infer<typeof StackSessionsOperation>;
export type StackSessionsWriteOperation = z.infer<typeof StackSessionsWriteOperation>;
export type DbInstancesOperation = z.infer<typeof DbInstancesOperation>;
export type DockerInfoOperation = z.infer<typeof DockerInfoOperation>;
export type DockerContainerListOperation = z.infer<typeof DockerContainerListOperation>;
export type DockerContainerActionOperation = z.infer<typeof DockerContainerActionOperation>;
export type DockerContainerLogsOperation = z.infer<typeof DockerContainerLogsOperation>;
export type DockerImageListOperation = z.infer<typeof DockerImageListOperation>;
export type DockerImagePullOperation = z.infer<typeof DockerImagePullOperation>;
export type DockerImageRemoveOperation = z.infer<typeof DockerImageRemoveOperation>;
export type DockerNetworkListOperation = z.infer<typeof DockerNetworkListOperation>;
export type DockerNetworkCreateOperation = z.infer<typeof DockerNetworkCreateOperation>;
export type DockerNetworkRemoveOperation = z.infer<typeof DockerNetworkRemoveOperation>;
export type DockerStatsOperation = z.infer<typeof DockerStatsOperation>;
export type DockerVolumeListOperation = z.infer<typeof DockerVolumeListOperation>;
export type DockerVolumeCreateOperation = z.infer<typeof DockerVolumeCreateOperation>;
export type DockerVolumeRemoveOperation = z.infer<typeof DockerVolumeRemoveOperation>;
export type DockerComposeListOperation = z.infer<typeof DockerComposeListOperation>;
export type DockerComposeReadOperation = z.infer<typeof DockerComposeReadOperation>;
export type DockerComposeWriteOperation = z.infer<typeof DockerComposeWriteOperation>;
export type DockerComposeDeleteOperation = z.infer<typeof DockerComposeDeleteOperation>;
export type DockerComposeActionOperation = z.infer<typeof DockerComposeActionOperation>;
export type DockerJobOperation = z.infer<typeof DockerJobOperation>;
export type SiteListOperation = z.infer<typeof SiteListOperation>;
export type SiteCreateOperation = z.infer<typeof SiteCreateOperation>;
export type SiteUpdateOperation = z.infer<typeof SiteUpdateOperation>;
export type SiteToggleOperation = z.infer<typeof SiteToggleOperation>;
export type SiteDeleteOperation = z.infer<typeof SiteDeleteOperation>;
export type SiteDatabaseLinkOperation = z.infer<typeof SiteDatabaseLinkOperation>;
export type SiteDatabaseUnlinkOperation = z.infer<typeof SiteDatabaseUnlinkOperation>;
export type SiteAppRestartOperation = z.infer<typeof SiteAppRestartOperation>;
export type SiteAppLogsOperation = z.infer<typeof SiteAppLogsOperation>;
export type SiteAppStatusOperation = z.infer<typeof SiteAppStatusOperation>;
export type SiteAppPowerOperation = z.infer<typeof SiteAppPowerOperation>;
export type SiteAppReadOperation = z.infer<typeof SiteAppReadOperation>;
export type SiteAppWriteOperation = z.infer<typeof SiteAppWriteOperation>;
export type SiteAppPrepareOperation = z.infer<typeof SiteAppPrepareOperation>;
export type SiteLogsOperation = z.infer<typeof SiteLogsOperation>;
export type SiteTerminalOperation = z.infer<typeof SiteTerminalOperation>;
export type SiteSshGetOperation = z.infer<typeof SiteSshGetOperation>;
export type SiteSshKeyAddOperation = z.infer<typeof SiteSshKeyAddOperation>;
export type SiteSshKeyRemoveOperation = z.infer<typeof SiteSshKeyRemoveOperation>;
export type SiteSslIssueOperation = z.infer<typeof SiteSslIssueOperation>;
export type SiteCaOperation = z.infer<typeof SiteCaOperation>;
export type SiteJobOperation = z.infer<typeof SiteJobOperation>;
export type UserCreateOperation = z.infer<typeof UserCreateOperation>;
export type FirewallStatusOperation = z.infer<typeof FirewallStatusOperation>;
export type FirewallEnableOperation = z.infer<typeof FirewallEnableOperation>;
export type FirewallDisableOperation = z.infer<typeof FirewallDisableOperation>;
export type FirewallRuleAddOperation = z.infer<typeof FirewallRuleAddOperation>;
export type FirewallRuleRemoveOperation = z.infer<typeof FirewallRuleRemoveOperation>;
export type FirewallDockerOperation = z.infer<typeof FirewallDockerOperation>;
export type FirewallConfirmOperation = z.infer<typeof FirewallConfirmOperation>;
export type FirewallCancelOperation = z.infer<typeof FirewallCancelOperation>;
export type FirewallProtectOperation = z.infer<typeof FirewallProtectOperation>;
export type FirewallInstallOperation = z.infer<typeof FirewallInstallOperation>;
export type FirewallJobOperation = z.infer<typeof FirewallJobOperation>;
export type PanelChallengePublishOperation = z.infer<typeof PanelChallengePublishOperation>;
export type PanelChallengeClearOperation = z.infer<typeof PanelChallengeClearOperation>;
export type NyraUpdateOperation = z.infer<typeof NyraUpdateOperation>;
export type NyraUpdateCheckOperation = z.infer<typeof NyraUpdateCheckOperation>;
export type NyraUpdateInstallOperation = z.infer<typeof NyraUpdateInstallOperation>;
export type NyraUpdateJobOperation = z.infer<typeof NyraUpdateJobOperation>;
export type SystemUpdatesOperation = z.infer<typeof SystemUpdatesOperation>;
export type SystemUpdatesCheckOperation = z.infer<typeof SystemUpdatesCheckOperation>;
export type SystemUpdatesInstallOperation = z.infer<typeof SystemUpdatesInstallOperation>;
export type SystemUpdatesJobOperation = z.infer<typeof SystemUpdatesJobOperation>;
export type SystemRebootOperation = z.infer<typeof SystemRebootOperation>;
export type FsListOperation = z.infer<typeof FsListOperation>;
export type FsMkdirOperation = z.infer<typeof FsMkdirOperation>;
export type FsRenameOperation = z.infer<typeof FsRenameOperation>;
export type FsDeleteOperation = z.infer<typeof FsDeleteOperation>;
export type FsReadOperation = z.infer<typeof FsReadOperation>;
export type FsWriteOperation = z.infer<typeof FsWriteOperation>;
export type FsCopyOperation = z.infer<typeof FsCopyOperation>;
export type FsMoveOperation = z.infer<typeof FsMoveOperation>;
export type FsEntry = z.infer<typeof FsEntry>;
export type FsListResult = z.infer<typeof FsListResult>;
export type FsReadResult = z.infer<typeof FsReadResult>;
