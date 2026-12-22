import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.hub.tags";

/** Usata dalla ricerca sul Docker Hub tramite fetcher, che scarta le risposte superate. */
export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const { search } = new URL(request.url);
  const response = await apiFetch(`/api/docker/hub/tags${search}`, { signal: request.signal });
  const body = (await response.json().catch(() => null)) as unknown;
  return body ?? { error: "risposta non valida dal server" };
}
