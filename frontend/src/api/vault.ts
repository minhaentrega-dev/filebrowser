import { fetchURL, StatusError } from "./utils";

// Cofre (rclone crypt) + provedores de armazenamento gerenciados pelo painel.
// Contrato do backend em /api/vault/*. Segredos de provedor nunca voltam
// nas respostas: só `hasSecret` indica que existe um guardado.

export type ProviderType = "s3" | "sftp" | "webdav" | "local";

export type ProviderFields = Record<string, string | number | undefined>;

export interface VaultProviderSummary {
  id: string;
  name: string;
  slug: string;
  type: ProviderType;
  primary: boolean;
  enabled: boolean;
  crypt: boolean;
  mounted: boolean;
  path: string;
}

export interface VaultProvider extends VaultProviderSummary {
  fields: ProviderFields;
  hasSecret: boolean;
}

export interface VaultEvent {
  at: number; // unix s
  msg: string;
}

export interface VaultStatus {
  enabled: boolean;
  unlocked: boolean;
  mounted: boolean;
  unlockedSince: number | null; // unix s
  autoLockMinutes: number; // 0 = nunca
  autoLockAt: number | null; // unix s
  providers: VaultProviderSummary[]; // só admin; não-admin recebe []
  events: VaultEvent[];
}

export interface CreateProviderPayload {
  name: string;
  type: ProviderType;
  crypt: boolean;
  fields: ProviderFields;
}

export interface UpdateProviderPayload {
  name: string;
  crypt: boolean;
  enabled: boolean;
  // Campo secreto vazio/ausente = manter o atual.
  fields: ProviderFields;
}

export type TestProviderPayload =
  { type: ProviderType; fields: ProviderFields } | { id: string };

export interface TestProviderResult {
  ok: boolean;
  error?: string;
}

// Campo secreto por tipo (mascarado no formulário; nunca volta do servidor).
export const SECRET_FIELD: Record<ProviderType, string | null> = {
  s3: "secretAccessKey",
  sftp: "password",
  webdav: "password",
  local: null,
};

export function normalizeStatus(raw: Partial<VaultStatus>): VaultStatus {
  return {
    enabled: raw.enabled === true,
    unlocked: raw.unlocked === true,
    mounted: raw.mounted === true,
    unlockedSince: raw.unlockedSince ?? null,
    autoLockMinutes: raw.autoLockMinutes ?? 0,
    autoLockAt: raw.autoLockAt ?? null,
    providers: Array.isArray(raw.providers) ? raw.providers : [],
    events: Array.isArray(raw.events) ? raw.events : [],
  };
}

// O backend pode responder erro em texto puro ou JSON {error|message}.
export function vaultErrorMessage(err: unknown): string {
  if (err instanceof Error) {
    const text = err.message.trim();
    if (text.startsWith("{")) {
      try {
        const parsed = JSON.parse(text) as {
          error?: string;
          message?: string;
        };
        if (parsed.error) return parsed.error;
        if (parsed.message) return parsed.message;
      } catch {
        /* texto puro */
      }
    }
    return text;
  }
  return String(err);
}

export function isStatusError(err: unknown, status: number): boolean {
  return err instanceof StatusError && err.status === status;
}

async function json<T>(url: string, opts?: ApiOpts): Promise<T> {
  const res = await fetchURL(url, opts ?? {});
  return (await res.json()) as T;
}

function postJSON<T>(url: string, body?: unknown): Promise<T> {
  return json<T>(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export async function getVaultStatus(): Promise<VaultStatus> {
  return normalizeStatus(await json<Partial<VaultStatus>>("/api/vault/status"));
}

export async function unlockVault(password: string): Promise<VaultStatus> {
  return normalizeStatus(
    await postJSON<Partial<VaultStatus>>("/api/vault/unlock", { password })
  );
}

export async function lockVault(): Promise<VaultStatus> {
  return normalizeStatus(
    await postJSON<Partial<VaultStatus>>("/api/vault/lock")
  );
}

export async function remountVault(): Promise<VaultStatus> {
  return normalizeStatus(
    await postJSON<Partial<VaultStatus>>("/api/vault/remount")
  );
}

export async function updateVaultSettings(
  autoLockMinutes: number
): Promise<VaultStatus> {
  const res = await fetchURL("/api/vault/settings", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ autoLockMinutes }),
  });
  return normalizeStatus((await res.json()) as Partial<VaultStatus>);
}

export async function listVaultProviders(): Promise<VaultProvider[]> {
  const list = await json<VaultProvider[]>("/api/vault/providers");
  return Array.isArray(list) ? list : [];
}

export async function createVaultProvider(
  payload: CreateProviderPayload
): Promise<VaultProvider> {
  return postJSON<VaultProvider>("/api/vault/providers", payload);
}

export async function updateVaultProvider(
  id: string,
  payload: UpdateProviderPayload
): Promise<VaultProvider | null> {
  const res = await fetchURL(`/api/vault/providers/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  const text = await res.text();
  if (!text) return null;
  try {
    const parsed = JSON.parse(text) as VaultProvider;
    return parsed && parsed.id ? parsed : null;
  } catch {
    return null;
  }
}

export async function deleteVaultProvider(id: string): Promise<void> {
  await fetchURL(`/api/vault/providers/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export async function testVaultProvider(
  payload: TestProviderPayload
): Promise<TestProviderResult> {
  return postJSON<TestProviderResult>("/api/vault/providers/test", payload);
}
