const SERVER_URL = process.env.NYRA_SERVER_URL ?? "http://localhost:4000";

export function apiFetch(request: Request, path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers);
  const cookie = request.headers.get("cookie");
  if (cookie) {
    headers.set("cookie", cookie);
  }
  return fetch(`${SERVER_URL}${path}`, { ...init, headers });
}

export function forwardSetCookie(response: Response, headers: Headers): void {
  for (const setCookie of response.headers.getSetCookie()) {
    headers.append("set-cookie", setCookie);
  }
}

export type CurrentUser = {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
  totpEnabled: boolean;
};

export async function getCurrentUser(request: Request): Promise<CurrentUser | null> {
  const response = await apiFetch(request, "/api/auth/me");
  if (!response.ok) {
    return null;
  }
  return (await response.json()) as CurrentUser;
}
