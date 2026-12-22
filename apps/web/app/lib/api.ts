/** Chiamata alle API di Nyra: stessa origine, il cookie di sessione lo aggiunge il browser. */
export function apiFetch(path: string, init: RequestInit = {}): Promise<Response> {
  return fetch(path, init);
}

/** Codifica in base64 senza passare da stringhe intermedie. */
export function toBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const url = reader.result as string; // data:<tipo>;base64,<contenuto>
      resolve(url.slice(url.indexOf(",") + 1));
    };
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
  });
}

export type CurrentUser = {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
  totpEnabled: boolean;
};

export async function getCurrentUser(): Promise<CurrentUser | null> {
  const response = await apiFetch("/api/auth/me");
  if (!response.ok) {
    return null;
  }
  return (await response.json()) as CurrentUser;
}
