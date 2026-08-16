export type User = { id: string; email: string };
export type Bundle = { id: string; job_id: string; size_bytes: number; sha256: string; validation_status: "valid" | "valid_with_warnings"; warnings: string[]; created_at: string };
export type Job = { id: string; document_id: string; status: "queued" | "processing" | "succeeded" | "failed"; attempt: number; max_attempts: number; error_code?: string; error_message?: string; started_at?: string; completed_at?: string; created_at: string; updated_at: string; bundle?: Bundle };

const base = import.meta.env.VITE_API_BASE_URL ?? "/api/v1";
type APIError = { error?: { code?: string; message?: string } };

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await fetch(`${base}${path}`, { credentials: "include", ...init });
  if (!response.ok) {
    const payload = await response.json().catch(() => ({} as APIError));
    throw new Error((payload as APIError).error?.message ?? "La solicitud no se pudo completar.");
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export const api = {
  me: () => request<{ user: User }>("/me"),
  register: (email: string, password: string) => request<{ user: User }>("/auth/register", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ email, password }) }),
  login: (email: string, password: string) => request<{ user: User }>("/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ email, password }) }),
  logout: () => request<void>("/auth/logout", { method: "POST" }),
  upload: (file: File) => { const form = new FormData(); form.append("file", file); return request<{ job_id: string; status: string }>("/documents", { method: "POST", body: form }); },
  jobs: () => request<{ jobs: Job[] }>("/jobs"),
  job: (id: string) => request<{ job: Job }>(`/jobs/${id}`),
  downloadURL: (id: string) => `${base}/jobs/${id}/download`,
};

