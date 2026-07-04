import { z } from "zod";

/** Dimensione massima (byte, decodificati) di un file trasferibile in un
 * singolo frame fs.read / fs.write: il framing ha MAX_FRAME_LENGTH = 8 MiB e
 * base64 gonfia di 4/3. File più grandi richiederanno il supporto streaming. */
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
});

export const FsListResult = z.object({
  entries: z.array(FsEntry),
});

export const FsReadResult = z.object({
  name: z.string(),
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
  }),
});

const FsReadOperation = z.object({
  type: z.literal("fs.read"),
  payload: z.object({
    path: FsPath,
  }),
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

const FirewallRuleAddOperation = z.object({
  type: z.literal("firewall.rule.add"),
  payload: z.object({
    port: z.number().int().min(1).max(65535),
    protocol: z.enum(["tcp", "udp"]),
    action: z.enum(["allow", "deny"]),
  }),
});

export const Operation = z.discriminatedUnion("type", [
  ServiceRestartOperation,
  UserCreateOperation,
  FirewallRuleAddOperation,
  FsListOperation,
  FsMkdirOperation,
  FsRenameOperation,
  FsDeleteOperation,
  FsReadOperation,
  FsWriteOperation,
  FsCopyOperation,
  FsMoveOperation,
]);

export type Operation = z.infer<typeof Operation>;
export type ServiceRestartOperation = z.infer<typeof ServiceRestartOperation>;
export type UserCreateOperation = z.infer<typeof UserCreateOperation>;
export type FirewallRuleAddOperation = z.infer<typeof FirewallRuleAddOperation>;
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
