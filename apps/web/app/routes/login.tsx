import { redirect } from "react-router";
import { LoginForm } from "~/components/login-form";
import { BrandLines, NyraLogo } from "~/components/logo";
import { apiFetch, getCurrentUser } from "~/lib/api";
import type { Route } from "./+types/login";

export async function clientLoader() {
  const statusResponse = await apiFetch("/api/setup/status");
  if (statusResponse.status === 404) {
    return { hidden: true }; // pagina rimasta aperta, ma l'indirizzo segreto va riaperto
  }
  const { needsSetup } = (await statusResponse.json()) as { needsSetup: boolean };
  if (needsSetup) {
    return redirect("/setup");
  }

  const user = await getCurrentUser();
  if (user) {
    return redirect("/");
  }

  return { hidden: false };
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const totpCode = formData.get("totpCode");

  const response = await apiFetch("/api/auth/login", {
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

  return redirect("/");
}

export default function Login({ actionData, loaderData }: Route.ComponentProps) {
  return (
    <div className="relative isolate flex min-h-svh flex-col items-center justify-center gap-6 brand-glow p-6 md:p-10">
      <BrandLines />
      <div className="flex w-full max-w-sm flex-col gap-6">
        <NyraLogo />
        {loaderData.hidden ? (
          <p role="alert" className="text-center text-sm text-muted-foreground">
            Per accedere apri il pannello dal suo indirizzo completo. Se non lo ricordi, sul server
            c&apos;è <code>sudo nyra info</code>.
          </p>
        ) : (
          <LoginForm error={actionData?.error} totpRequired={actionData?.totpRequired} />
        )}
      </div>
    </div>
  );
}
