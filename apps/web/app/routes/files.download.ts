import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/files.download";

// Route resource: proxa il download verso il server API preservando gli
// header (content-disposition) e lo streaming del corpo.
export async function loader({ request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  const path = url.searchParams.get("path") ?? "";
  return apiFetch(request, `/api/files/download?path=${encodeURIComponent(path)}`);
}
