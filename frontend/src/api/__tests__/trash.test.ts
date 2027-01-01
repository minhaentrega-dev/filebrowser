import { describe, it, expect, vi, beforeEach } from "vitest";

const fetchURL = vi.fn(async () => ({
  json: async () => ({ items: [], retentionDays: 30, totalSize: 0 }),
}));

vi.mock("../utils", () => ({
  fetchURL: (...args: unknown[]) => fetchURL(...(args as [])),
}));

import {
  listTrash,
  restoreTrashItem,
  deleteTrashItems,
  emptyTrash,
} from "../trash";

describe("api da lixeira", () => {
  beforeEach(() => fetchURL.mockClear());

  it("lista, restaura (com conflito renomeando), exclui e esvazia nas rotas certas", async () => {
    await listTrash();
    expect(fetchURL).toHaveBeenCalledWith("/api/trash", { method: "GET" });

    await restoreTrashItem("abc123");
    expect(fetchURL).toHaveBeenCalledWith("/api/trash/abc123/restore", {
      method: "POST",
    });

    await restoreTrashItem("abc123", true);
    expect(fetchURL).toHaveBeenCalledWith(
      "/api/trash/abc123/restore?onConflict=rename",
      { method: "POST" }
    );

    await deleteTrashItems(["a", "b"]);
    expect(fetchURL).toHaveBeenCalledWith("/api/trash/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids: ["a", "b"] }),
    });

    await emptyTrash();
    expect(fetchURL).toHaveBeenCalledWith("/api/trash/empty", {
      method: "POST",
    });
  });
});
