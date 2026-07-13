import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.logs";

/** Resource route per leggere i log di un container dal client. */
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const id = url.searchParams.get("id");
  if (!id) {
    return Response.json({ error: "id del container mancante" }, { status: 400 });
  }
  const tail = url.searchParams.get("tail") ?? "200";
  const response = await apiFetch(
    request,
    `/api/docker/containers/logs?id=${encodeURIComponent(id)}&tail=${encodeURIComponent(tail)}`,
  );
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
