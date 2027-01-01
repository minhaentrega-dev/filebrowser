import { beforeEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import { createPinia, setActivePinia } from "pinia";

const harness = vi.hoisted(() => ({
  post: vi.fn(),
}));

vi.mock("@/api", () => ({ files: { post: harness.post } }));
vi.mock("@/api/tus", () => ({ abortAllUploads: vi.fn() }));
vi.mock("@/utils/buttons", () => ({
  default: { loading: vi.fn(), done: vi.fn(), success: vi.fn() },
}));
vi.mock("@/stores/file", () => ({
  useFileStore: () => ({ reload: false }),
}));

import { useUploadStore } from "@/stores/upload";

function makeStore() {
  const pinia = createPinia();
  setActivePinia(pinia);
  const app = createApp({});
  app.use(pinia);
  app.provide("$showError", vi.fn());
  return app.runWithContext(() => useUploadStore());
}

const entry = (i: number, skipExisting = false) => ({
  path: `/files/OneDrive/dir${i % 100}/file-${i}.txt`,
  name: `file-${i}.txt`,
  file: { size: 10, lastModified: 1 } as File,
  overwrite: false,
  skipExisting,
  type: "blob" as ResourceType,
});

const waitFor = async (cond: () => boolean, timeout = 20000) => {
  const start = Date.now();
  while (!cond()) {
    if (Date.now() - start > timeout) throw new Error("timeout");
    await new Promise((r) => setTimeout(r, 10));
  }
};

describe("upload store at scale", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("window", {
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      setTimeout,
      setInterval,
      clearInterval,
    });
    vi.stubGlobal("localStorage", {
      getItem: () => null,
      setItem: vi.fn(),
      removeItem: vi.fn(),
    });
  });

  it("processes 50k files, counts skips on 409, queue stays bounded", async () => {
    harness.post.mockImplementation(async (path: string) => {
      if (path.endsWith("file-7.txt") || path.includes("file-10007")) {
        const err = new Error("409") as Error & { status?: number };
        err.status = 409;
        throw err;
      }
    });
    const store = makeStore();
    const prep = store.beginPreparing(50000);
    let maxQueued = 0;
    for (let i = 0; i < 50000; i += 500) {
      const chunk = Array.from({ length: 500 }, (_, j) => entry(i + j, true));
      store.enqueueMany(chunk);
      maxQueued = Math.max(maxQueued, store.queuedCount);
      await store.waitForQueueRoom(prep);
    }
    store.endPreparing(prep);
    await waitFor(() => store.doneCount + store.skippedCount === 50000);
    expect(store.skippedCount).toBe(2);
    expect(store.doneCount).toBe(49998);
    expect(store.failedCount).toBe(0);
    expect(store.queuedCount).toBe(0);
    // Backpressure: fila retida nunca passa muito do teto de 2000.
    expect(maxQueued).toBeLessThanOrEqual(2500);
  }, 30000);
});
