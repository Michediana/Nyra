import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/webserver.job";

/** Resource route usata dal client per il polling di un job site.* (emissione
 * certificati): inoltra la richiesta (con il cookie di sessione) al server API. */
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const jobId = url.searchParams.get("id");
  if (!jobId) {
    return Response.json({ error: "id del job mancante" }, { status: 400 });
  }
  const response = await apiFetch(request, `/api/sites/job/${encodeURIComponent(jobId)}`);
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
