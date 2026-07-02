import { Form, redirect } from "react-router";
import { Button } from "~/components/ui/button";
import { getCurrentUser } from "~/lib/api";
import type { Route } from "./+types/home";

export async function loader({ request }: Route.LoaderArgs) {
  const user = await getCurrentUser(request);
  if (!user) {
    return redirect("/login");
  }

  const serverUrl = process.env.NYRA_SERVER_URL ?? "http://localhost:4000";
  let serverStatus = "unreachable";
  try {
    const response = await fetch(`${serverUrl}/health`);
    const data = (await response.json()) as { status: string };
    serverStatus = data.status;
  } catch {
    // resta "unreachable"
  }

  return { user, serverUrl, serverStatus };
}

export default function Home({ loaderData }: Route.ComponentProps) {
  const { user, serverUrl, serverStatus } = loaderData;

  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4">
      <h1 className="text-2xl font-semibold">Nyra</h1>
      <p className="text-muted-foreground">
        Accesso effettuato come <strong>{user.username}</strong> ({user.role})
      </p>
      <p className="text-muted-foreground">
        apps/server ({serverUrl}): <strong>{serverStatus}</strong>
      </p>
      <Form method="post" action="/logout">
        <Button type="submit" variant="outline">
          Esci
        </Button>
      </Form>
    </main>
  );
}
