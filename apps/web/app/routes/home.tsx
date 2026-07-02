import { Button } from "~/components/ui/button";
import type { Route } from "./+types/home";

export async function loader() {
  const serverUrl = process.env.NYRA_SERVER_URL ?? "http://localhost:4000";
  try {
    const response = await fetch(`${serverUrl}/health`);
    const data = (await response.json()) as { status: string };
    return { serverUrl, serverStatus: data.status };
  } catch {
    return { serverUrl, serverStatus: "unreachable" };
  }
}

export default function Home({ loaderData }: Route.ComponentProps) {
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4">
      <h1 className="text-2xl font-semibold">Nyra</h1>
      <p className="text-muted-foreground">
        apps/server ({loaderData.serverUrl}): <strong>{loaderData.serverStatus}</strong>
      </p>
      <Button>shadcn/ui funziona</Button>
    </main>
  );
}
