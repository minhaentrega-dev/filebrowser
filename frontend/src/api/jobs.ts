import { fetchURL, removePrefix } from "./utils";

// Operações em segundo plano: o servidor executa e persiste o job, então
// fechar/recarregar a aba não interrompe apagar/copiar/mover.
export type JobAction = "delete" | "copy" | "move" | "rename" | "import";

export type JobStatus = "pending" | "running" | "done" | "error" | "cancelled";

export interface JobItem {
  src: string;
  dst?: string;
  override?: boolean;
  rename?: boolean;
  status: "pending" | "done" | "error";
  error?: string;
  // Importação em modo mover: item já apagado da origem (pós-verificação).
  deleted?: boolean;
}

export interface BackgroundJob {
  id: string;
  action: JobAction;
  status: JobStatus;
  items: JobItem[];
  total: number;
  done: number;
  failed: number;
  createdAt: number;
  updatedAt: number;
  finishedAt?: number;
  // Campos de importação (action "import"); ausentes nos outros jobs.
  sourceName?: string;
  dest?: string;
  bytesTotal?: number;
  bytesDone?: number;
  filesTotal?: number;
  filesDone?: number;
  filesSkipped?: number;
  // Importação em modo mover: apaga da origem após copiar e verificar.
  move?: boolean;
  filesDeleted?: number;
  speedBps?: number;
  etaSeconds?: number;
  // Aviso transitório, ex.: "pausado: cofre trancado".
  note?: string;
}

// As URLs da UI vêm com prefixo /files e segmentos percent-encoded; o job
// guarda o caminho virtual decodificado (igual ao que as rotas antigas
// recebiam via URL/query já decodificados pelo servidor).
export function toVirtualPath(url: string): string {
  const path = removePrefix(url);
  try {
    return decodeURIComponent(path);
  } catch {
    return path;
  }
}

export async function createJob(
  action: JobAction,
  items: { src: string; dst?: string; override?: boolean; rename?: boolean }[]
): Promise<BackgroundJob> {
  const res = await fetchURL("/api/jobs", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action, items }),
  });
  return (await res.json()) as BackgroundJob;
}

export async function listJobs(): Promise<BackgroundJob[]> {
  const res = await fetchURL("/api/jobs", { method: "GET" });
  return (await res.json()) as BackgroundJob[];
}

export async function cancelJob(id: string): Promise<BackgroundJob> {
  const res = await fetchURL(`/api/jobs/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
  });
  return (await res.json()) as BackgroundJob;
}

export async function retryJob(id: string): Promise<BackgroundJob> {
  const res = await fetchURL(`/api/jobs/${encodeURIComponent(id)}/retry`, {
    method: "POST",
  });
  return (await res.json()) as BackgroundJob;
}
