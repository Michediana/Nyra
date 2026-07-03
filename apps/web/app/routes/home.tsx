import { ActivityIcon, DatabaseIcon, HardDriveIcon } from "lucide-react";
import { Badge } from "~/components/ui/badge";
import {
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import type { Route } from "./+types/home";

export async function loader() {
  const serverUrl = process.env.NYRA_SERVER_URL ?? "http://localhost:4000";
  let serverStatus = "unreachable";
  try {
    const response = await fetch(`${serverUrl}/health`);
    const data = (await response.json()) as { status: string };
    serverStatus = data.status;
  } catch {
    // resta "unreachable"
  }

  return { serverUrl, serverStatus };
}

export default function Home({ loaderData }: Route.ComponentProps) {
  const { serverUrl, serverStatus } = loaderData;
  const serverOk = serverStatus === "ok";

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="grid auto-rows-min gap-4 md:grid-cols-3">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ActivityIcon className="size-4" />
              Server API
              <Badge variant={serverOk ? "secondary" : "destructive"} className="ml-auto">
                {serverOk ? "online" : "offline"}
              </Badge>
            </CardTitle>
            <CardDescription>{serverUrl}</CardDescription>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <DatabaseIcon className="size-4" />
              Database
              <Badge variant="secondary" className="ml-auto">
                SQLite
              </Badge>
            </CardTitle>
            <CardDescription>Drizzle ORM, migrazioni applicate</CardDescription>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <HardDriveIcon className="size-4" />
              System agent
              <Badge variant="outline" className="ml-auto">
                socket unix
              </Badge>
            </CardTitle>
            <CardDescription>Operazioni privilegiate via @nyra/protocol</CardDescription>
          </CardHeader>
        </Card>
      </div>
      <div className="min-h-64 flex-1 rounded-xl bg-muted/50" />
    </div>
  );
}
