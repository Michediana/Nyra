import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/system.processes";

/** Resource route per il polling dei processi dalla dashboard. */
export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/system/processes");
  const body = (await response.json().catch(() => null)) as unknown;
  return Response.json(body ?? { error: "risposta non valida dal server" }, {
    status: response.status,
  });
}
