import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.compose.file";

/** Resource route per leggere il docker-compose.yml di un progetto dal client. */
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const name = url.searchParams.get("name");
  if (!name) {
    return Response.json({ error: "nome del progetto mancante" }, { status: 400 });
  }
  const response = await apiFetch(
    request,
    `/api/docker/compose/file?name=${encodeURIComponent(name)}`,
  );
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
