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
    <main>
      <h1>Nyra</h1>
      <p>
        apps/server ({loaderData.serverUrl}): <strong>{loaderData.serverStatus}</strong>
      </p>
    </main>
  );
}
