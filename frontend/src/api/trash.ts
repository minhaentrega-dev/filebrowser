import { fetchURL } from "./utils";

// Lixeira estilo Google Drive: apagar move pra cá; restaurar, excluir
// permanentemente ou esvaziar; expurgo automático após o prazo configurado.
export interface TrashItem {
  id: string;
  name: string;
  originalPath: string;
  isDir: boolean;
  size: number;
  deletedAt: number;
  expiresAt: number;
  daysRemaining: number;
}

export interface TrashList {
  items: TrashItem[];
  retentionDays: number;
  totalSize: number;
}

export async function listTrash(): Promise<TrashList> {
  const res = await fetchURL("/api/trash", { method: "GET" });
  return (await res.json()) as TrashList;
}

export async function restoreTrashItem(
  id: string,
  onConflictRename = false
): Promise<{ path: string }> {
  const query = onConflictRename ? "?onConflict=rename" : "";
  const res = await fetchURL(`/api/trash/${id}/restore${query}`, {
    method: "POST",
  });
  return (await res.json()) as { path: string };
}

export async function deleteTrashItems(ids: string[]): Promise<void> {
  await fetchURL("/api/trash/delete", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids }),
  });
}

export async function emptyTrash(): Promise<void> {
  await fetchURL("/api/trash/empty", { method: "POST" });
}
