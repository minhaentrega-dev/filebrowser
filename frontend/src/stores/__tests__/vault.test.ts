import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { VaultProvider, VaultStatus } from "@/api/vault";

const harness = vi.hoisted(() => ({
  getVaultStatus: vi.fn(),
  unlockVault: vi.fn(),
  lockVault: vi.fn(),
  remountVault: vi.fn(),
  updateVaultSettings: vi.fn(),
  listVaultProviders: vi.fn(),
  createVaultProvider: vi.fn(),
  updateVaultProvider: vi.fn(),
  deleteVaultProvider: vi.fn(),
  testVaultProvider: vi.fn(),
  fileStore: { reload: false },
}));

vi.mock("@/api/vault", () => ({
  getVaultStatus: harness.getVaultStatus,
  unlockVault: harness.unlockVault,
  lockVault: harness.lockVault,
  remountVault: harness.remountVault,
  updateVaultSettings: harness.updateVaultSettings,
  listVaultProviders: harness.listVaultProviders,
  createVaultProvider: harness.createVaultProvider,
  updateVaultProvider: harness.updateVaultProvider,
  deleteVaultProvider: harness.deleteVaultProvider,
  testVaultProvider: harness.testVaultProvider,
}));
vi.mock("@/stores/file", () => ({
  useFileStore: () => harness.fileStore,
}));

import { useVaultStore, VAULT_POLL_MS } from "@/stores/vault";

const status = (over: Partial<VaultStatus> = {}): VaultStatus => ({
  enabled: true,
  unlocked: false,
  mounted: false,
  unlockedSince: null,
  autoLockMinutes: 60,
  autoLockAt: null,
  providers: [],
  events: [],
  ...over,
});

const provider = (over: Partial<VaultProvider> = {}): VaultProvider => ({
  id: "p1",
  name: "Principal",
  slug: "principal",
  type: "s3",
  primary: true,
  enabled: true,
  crypt: true,
  mounted: true,
  path: "/",
  fields: { bucket: "b" },
  hasSecret: true,
  ...over,
});

let visibility = "visible";

beforeEach(() => {
  vi.clearAllMocks();
  harness.fileStore.reload = false;
  visibility = "visible";
  setActivePinia(createPinia());
  vi.stubGlobal("window", {
    // Indireção pra respeitar vi.useFakeTimers() instalado depois.
    setTimeout: (fn: () => void, ms?: number) => globalThis.setTimeout(fn, ms),
    clearTimeout: (id?: number) => globalThis.clearTimeout(id),
    addEventListener: vi.fn(),
  });
  vi.stubGlobal("document", {
    get visibilityState() {
      return visibility;
    },
    addEventListener: vi.fn(),
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("vault store", () => {
  it("refresh expõe locked e minutos até o auto-lock", async () => {
    const now = Math.floor(Date.now() / 1000);
    harness.getVaultStatus.mockResolvedValue(
      status({ unlocked: true, mounted: true, autoLockAt: now + 30 * 60 + 5 })
    );
    const store = useVaultStore();
    await store.refresh();
    expect(store.enabled).toBe(true);
    expect(store.locked).toBe(false);
    expect(store.minutesUntilAutoLock).toBe(31);

    harness.getVaultStatus.mockResolvedValue(status());
    await store.refresh();
    expect(store.locked).toBe(true);
    expect(store.minutesUntilAutoLock).toBeNull();
  });

  it("falha no status mantém o estado anterior (sem quebrar a UI)", async () => {
    harness.getVaultStatus.mockRejectedValue(new Error("404"));
    const store = useVaultStore();
    await expect(store.refresh()).resolves.toBeNull();
    expect(store.enabled).toBe(false);
    expect(store.locked).toBe(false);
  });

  it("ensureLoaded deduplica a primeira leitura", async () => {
    harness.getVaultStatus.mockResolvedValue(status());
    const store = useVaultStore();
    const [a, b] = await Promise.all([
      store.ensureLoaded(),
      store.ensureLoaded(),
    ]);
    expect(a?.enabled).toBe(true);
    expect(b?.enabled).toBe(true);
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(1);
    await store.ensureLoaded();
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(1);
  });

  it("unlock/lock/settings aplicam o status e recarregam a listagem", async () => {
    harness.getVaultStatus.mockResolvedValue(status());
    const store = useVaultStore();
    await store.refresh();
    expect(harness.fileStore.reload).toBe(false);

    harness.unlockVault.mockResolvedValue(
      status({ unlocked: true, mounted: true })
    );
    await store.unlock("senha");
    expect(harness.unlockVault).toHaveBeenCalledWith("senha");
    expect(store.unlocked).toBe(true);
    expect(harness.fileStore.reload).toBe(true);

    harness.fileStore.reload = false;
    harness.lockVault.mockResolvedValue(status());
    await store.lock();
    expect(store.locked).toBe(true);
    expect(harness.fileStore.reload).toBe(true);

    harness.updateVaultSettings.mockResolvedValue(
      status({ autoLockMinutes: 0 })
    );
    await store.setAutoLockMinutes(0);
    expect(store.status?.autoLockMinutes).toBe(0);
  });

  it("polling de 15s só busca com a aba visível", async () => {
    vi.useFakeTimers();
    harness.getVaultStatus.mockResolvedValue(status());
    const store = useVaultStore();
    store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(VAULT_POLL_MS);
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(2);

    visibility = "hidden";
    await vi.advanceTimersByTimeAsync(VAULT_POLL_MS * 3);
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(2);

    visibility = "visible";
    await vi.advanceTimersByTimeAsync(VAULT_POLL_MS);
    expect(harness.getVaultStatus).toHaveBeenCalledTimes(3);
  });

  it("CRUD de provedores atualiza a lista local", async () => {
    harness.getVaultStatus.mockResolvedValue(status({ unlocked: true }));
    harness.listVaultProviders.mockResolvedValue([provider()]);
    const store = useVaultStore();
    await store.loadProviders();
    expect(store.providers).toHaveLength(1);

    const created = provider({ id: "p2", name: "Backup", primary: false });
    harness.createVaultProvider.mockResolvedValue(created);
    await store.addProvider({
      name: "Backup",
      type: "s3",
      crypt: true,
      fields: { bucket: "b2" },
    });
    expect(store.providers.map((p) => p.id)).toEqual(["p1", "p2"]);

    harness.updateVaultProvider.mockResolvedValue(
      provider({ id: "p2", name: "Backup 2", primary: false })
    );
    await store.editProvider("p2", {
      name: "Backup 2",
      crypt: true,
      enabled: true,
      fields: {},
    });
    expect(store.providers[1].name).toBe("Backup 2");

    // PUT sem corpo: recarrega a lista do servidor.
    harness.updateVaultProvider.mockResolvedValue(null);
    harness.listVaultProviders.mockResolvedValue([provider()]);
    await store.editProvider("p2", {
      name: "X",
      crypt: true,
      enabled: true,
      fields: {},
    });
    expect(store.providers.map((p) => p.id)).toEqual(["p1"]);

    harness.deleteVaultProvider.mockResolvedValue(undefined);
    await store.removeProvider("p1");
    expect(store.providers).toHaveLength(0);

    harness.testVaultProvider.mockResolvedValue({ ok: true });
    await expect(store.testProvider({ id: "p9" })).resolves.toEqual({
      ok: true,
    });
  });
});
