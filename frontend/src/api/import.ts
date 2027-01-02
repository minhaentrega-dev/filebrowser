import { fetchURL } from "./utils";
import type { BackgroundJob } from "./jobs";
import type { VaultProviderSummary } from "./vault";

// Importação de arquivos de outros armazenamentos (Google Drive, OneDrive,
// Dropbox, iCloud, S3, SFTP, WebDAV…) pra dentro do cofre. O servidor
// navega na origem, estima o tamanho e executa a cópia como job em segundo
// plano (action "import", ver api/jobs.ts). Erros vêm como {error} ou texto
// puro — use vaultErrorMessage (api/vault.ts) pra exibir.

export interface ImportEntry {
  name: string;
  // Caminho absoluto na origem (é o que vai na seleção/importação).
  path: string;
  isDir: boolean;
  size: number;
  modTime: string; // ISO 8601 (pode vir vazio em alguns provedores)
}

export interface ImportBrowseResult {
  path: string;
  entries: ImportEntry[]; // ordenadas: pastas primeiro
}

export interface ImportEstimate {
  files: number;
  bytes: number;
  // false = o provedor não soube o tamanho (ex.: pastas do Drive).
  known: boolean;
}

export interface CreateImportPayload {
  providerId: string;
  paths: string[];
  dest: string; // pasta destino no cofre, ex.: "/Importados"
  // false = copiar (mantém na origem); true = mover (apaga da origem
  // depois de copiar e verificar; falha não apaga).
  move: boolean;
  overwrite: boolean;
  bwlimit: string; // ex.: "5M"; "" = sem limite
}

async function postJSON<T>(url: string, body: unknown): Promise<T> {
  const res = await fetchURL(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  return (await res.json()) as T;
}

// Lista uma pasta da origem. path "" = raiz do provedor.
export async function browseImport(
  providerId: string,
  path: string
): Promise<ImportBrowseResult> {
  const result = await postJSON<Partial<ImportBrowseResult>>(
    "/api/import/browse",
    { providerId, path }
  );
  return {
    path: result.path ?? path,
    entries: Array.isArray(result.entries) ? result.entries : [],
  };
}

export async function estimateImport(
  providerId: string,
  paths: string[]
): Promise<ImportEstimate> {
  const result = await postJSON<Partial<ImportEstimate>>(
    "/api/import/estimate",
    { providerId, paths }
  );
  return {
    files: result.files ?? 0,
    bytes: result.bytes ?? 0,
    known: result.known === true,
  };
}

// Regra de criptografia da importação: tudo que entra é cifrado (conteúdo
// + nomes) igual ao resto do cofre, então o destino NÃO pode ficar dentro
// de um provedor com crypt desligado. O provedor principal ocupa a raiz
// ("/"); cada outro provedor ocupa "/<slug>" (provider.path). Devolve o
// provedor que bloquearia o destino, ou null se o destino é cifrado.
// (O backend também bloqueia; isto é pra avisar antes de confirmar.)
export function destCryptBlocker(
  dest: string,
  providers: VaultProviderSummary[]
): VaultProviderSummary | null {
  const normalized = "/" + String(dest ?? "").trim().replace(/^\/+|\/+$/g, "");
  let owner: VaultProviderSummary | null = null;
  for (const provider of providers) {
    if (provider.primary) {
      owner ??= provider;
      continue;
    }
    const base = provider.path || `/${provider.slug}`;
    if (normalized === base || normalized.startsWith(base + "/")) {
      // Prefixo mais longo vence (provedor dentro de provedor não existe,
      // mas slug parecido não pode roubar o destino de outro).
      if (!owner || owner.primary || base.length > (owner.path || "").length) {
        owner = provider;
      }
    }
  }
  return owner && !owner.crypt ? owner : null;
}

// Cria o job de importação (202). Acompanhe pelo painel de tarefas
// (stores/jobs.ts / BackgroundJobs.vue).
export async function createImport(
  payload: CreateImportPayload
): Promise<BackgroundJob> {
  return postJSON<BackgroundJob>("/api/import", payload);
}
