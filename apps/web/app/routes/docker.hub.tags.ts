import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.hub.tags";

/** Resource route per i tag di un'immagine sul Docker Hub: inoltra la
 * richiesta con il cookie di sessione al server API. */
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const name = url.searchParams.get("name")?.trim();
  if (!name) {
    return Response.json({ error: "nome dell'immagine mancante" }, { status: 400 });
  }
  const q = url.searchParams.get("q")?.trim();
  const search = new URLSearchParams({ name });
  if (q) search.set("q", q);
  const response = await apiFetch(request, `/api/docker/hub/tags?${search}`);
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
