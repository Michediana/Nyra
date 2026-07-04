import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/files.content";

// Deve combaciare con MAX_FS_FILE_BYTES di @nyra/protocol.
const MAX_UPLOAD_BYTES = 5 * 1024 * 1024;

// Route resource: salva il contenuto testuale di un file passando
// dall'endpoint upload del server API (che a sua volta inoltra all'agent).
export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const path = String(formData.get("path") ?? "");
  const content = String(formData.get("content") ?? "");

  const separator = path.lastIndexOf("/");
  if (!path.startsWith("/") || separator === path.length - 1) {
    return { error: "percorso non valido" };
  }
  const bytes = Buffer.from(content, "utf8");
  if (bytes.length > MAX_UPLOAD_BYTES) {
    return { error: `il file supera il limite di ${MAX_UPLOAD_BYTES / (1024 * 1024)} MB` };
  }

  const dir = separator === 0 ? "/" : path.slice(0, separator);
  const name = path.slice(separator + 1);
  const response = await apiFetch(request, "/api/files/upload", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ path: dir, name, contentBase64: bytes.toString("base64") }),
  });

  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return { error: body?.error ?? `salvataggio fallito (HTTP ${response.status})` };
  }
  return { ok: true as const, error: null };
}
