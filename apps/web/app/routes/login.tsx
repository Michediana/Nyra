import { redirect } from "react-router";
import { ServerIcon } from "lucide-react";
import { LoginForm } from "~/components/login-form";
import { apiFetch, forwardSetCookie, getCurrentUser } from "~/lib/api";
import type { Route } from "./+types/login";

export async function loader({ request }: Route.LoaderArgs) {
  const statusResponse = await apiFetch(request, "/api/setup/status");
  const { needsSetup } = (await statusResponse.json()) as { needsSetup: boolean };
  if (needsSetup) {
    return redirect("/setup");
  }

  const user = await getCurrentUser(request);
  if (user) {
    return redirect("/");
  }

  return null;
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const totpCode = formData.get("totpCode");

  const response = await apiFetch(request, "/api/auth/login", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username: formData.get("username"),
      password: formData.get("password"),
      totpCode: totpCode ? String(totpCode) : undefined,
    }),
  });

  const data = (await response.json()) as { error?: string; totpRequired?: boolean };
  if (!response.ok) {
    return { error: data.error ?? "Errore imprevisto", totpRequired: data.totpRequired ?? false };
  }

  const headers = new Headers();
  forwardSetCookie(response, headers);
  return redirect("/", { headers });
}

export default function Login({ actionData }: Route.ComponentProps) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <span className="flex items-center gap-2 self-center font-medium">
          <span className="flex size-6 items-center justify-center rounded-md bg-primary text-primary-foreground">
            <ServerIcon className="size-4" />
          </span>
          Nyra
        </span>
        <LoginForm error={actionData?.error} totpRequired={actionData?.totpRequired} />
      </div>
    </div>
  );
}
