import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.hub.search";

/** Resource route per la ricerca di immagini sul Docker Hub: inoltra la
 * richiesta con il cookie di sessione al server API. */
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const q = url.searchParams.get("q")?.trim();
  if (!q) {
    return Response.json({ results: [] });
  }
  const response = await apiFetch(
    request,
    `/api/docker/hub/search?q=${encodeURIComponent(q)}`,
  );
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
