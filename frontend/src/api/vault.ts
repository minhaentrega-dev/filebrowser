import { fetchURL, StatusError } from "./utils";

// Cofre (rclone crypt) + provedores de armazenamento gerenciados pelo painel.
// Contrato do backend em /api/vault/*. Segredos de provedor nunca voltam
// nas respostas: só `hasSecret` indica que existe um guardado.

export type ProviderType =
  | "s3"
  | "sftp"
  | "webdav"
  | "local"
  // Principal herdado (config base do servidor); não é criável pelo painel.
  | "storagebox"
  | "drive"
  | "onedrive"
  | "dropbox"
  | "icloud";

// Tipos que conectam via OAuth (botão "Conectar com OAuth" ou token manual
// do `rclone authorize`).
export type OAuthProviderType = "drive" | "onedrive" | "dropbox";

export const OAUTH_PROVIDER_TYPES: OAuthProviderType[] = [
  "drive",
  "onedrive",
  "dropbox",
];

export function isOAuthProviderType(
  type: ProviderType
): type is OAuthProviderType {
  return (OAUTH_PROVIDER_TYPES as ProviderType[]).includes(type);
}

export type ProviderFields = Record<string, string | undefined>;

export interface VaultProviderSummary {
  id: string;
  name: string;
  slug: string;
  type: ProviderType;
  primary: boolean;
  enabled: boolean;
  crypt: boolean;
  // Origem conectada só pra uma importação: credencial cifrada enquanto
  // dura e descartada ao terminar (a menos que o usuário salve pra reusar).
  temporary?: boolean;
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
  // true = conexão temporária de importação (descartada ao fim dela).
  temporary?: boolean;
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
// Nos tipos OAuth o segredo é o token; no iCloud, a senha específica de app.
// (clientSecret/trustToken também são secretos no servidor, mas o formulário
// os trata como campos de senha à parte — ver ProviderForm.)
export const SECRET_FIELD: Record<ProviderType, string | null> = {
  s3: "secretAccessKey",
  sftp: "password",
  webdav: "password",
  local: null,
  storagebox: null,
  drive: "token",
  onedrive: "token",
  dropbox: "token",
  icloud: "password",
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
    // Backend devolve "400 Bad Request (motivo)": mostra só o motivo.
    const withReason = text.match(/^\d{3} [^(]+\((.+)\)$/s);
    if (withReason) return withReason[1].trim();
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

// Inicia o fluxo OAuth no servidor: devolve a URL de autorização do
// provedor. O frontend abre essa URL em nova aba; o callback no servidor
// cria o provedor e redireciona pra /import?connected=1 (ou
// /settings/vault?connected=1). Erro vem como {error} ou texto puro —
// use vaultErrorMessage pra exibir.
export async function startOAuth(
  type: OAuthProviderType,
  name: string,
  clientId: string,
  clientSecret: string,
  temporary = false
): Promise<{ url: string }> {
  return postJSON<{ url: string }>("/api/vault/oauth/start", {
    type,
    name,
    clientId,
    clientSecret,
    temporary,
  });
}
