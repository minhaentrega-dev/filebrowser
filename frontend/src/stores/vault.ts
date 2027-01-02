import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  createVaultProvider,
  isStatusError,
  deleteVaultProvider,
  getVaultStatus,
  listVaultProviders,
  lockVault,
  remountVault,
  testVaultProvider,
  unlockVault,
  updateVaultProvider,
  updateVaultSettings,
  type CreateProviderPayload,
  type TestProviderPayload,
  type TestProviderResult,
  type UpdateProviderPayload,
  type VaultProvider,
  type VaultStatus,
} from "@/api/vault";
import { useFileStore } from "./file";

// Estado do cofre (montagem crypt) + provedores. Polling leve de 15s só com
// a aba visível: pega auto-lock, queda de montagem e desbloqueio feito em
// outra aba/sessão sem recarregar a página.
export const VAULT_POLL_MS = 15000;

export const useVaultStore = defineStore("vault", () => {
  const status = ref<VaultStatus | null>(null);
  const providers = ref<VaultProvider[]>([]);
  const loadingProviders = ref(false);
  // Ação em andamento ("unlock" | "lock" | "remount" | "settings" | ...),
  // pra desabilitar botões e mostrar progresso sem travar a tela.
  const busy = ref<string | null>(null);
  // Modal "digite a senha do cofre": aberto quando uma ação recebe 428
  // (montagem adotada após restart, chave fora da memória).
  const passwordPromptOpen = ref(false);
  let passwordPromptResolve: ((password: string | null) => void) | null = null;

  const askVaultPassword = (): Promise<string | null> =>
    new Promise((resolve) => {
      passwordPromptResolve = resolve;
      passwordPromptOpen.value = true;
    });

  const answerVaultPassword = (password: string | null) => {
    passwordPromptOpen.value = false;
    passwordPromptResolve?.(password);
    passwordPromptResolve = null;
  };

  const now = ref(Math.floor(Date.now() / 1000));

  let timer: number | null = null;
  let started = false;
  let inFlight: Promise<VaultStatus | null> | null = null;

  const enabled = computed(() => status.value?.enabled === true);
  const unlocked = computed(() => status.value?.unlocked === true);
  const mounted = computed(() => status.value?.mounted === true);
  const locked = computed(() => enabled.value && !unlocked.value);

  // Minutos até o auto-lock (null quando não há prazo). Arredonda pra cima:
  // "em 1 min" até o último segundo.
  const minutesUntilAutoLock = computed<number | null>(() => {
    const at = status.value?.autoLockAt;
    if (!unlocked.value || at === null || at === undefined) return null;
    return Math.max(0, Math.ceil((at - now.value) / 60));
  });

  const applyStatus = (next: VaultStatus) => {
    const wasUnlocked = status.value?.unlocked === true;
    const wasKnown = status.value !== null;
    status.value = next;
    now.value = Math.floor(Date.now() / 1000);
    // Trancou/destrancou (aqui ou em outra sessão): a listagem precisa
    // recarregar — destrancado mostra os arquivos, trancado sai da listagem.
    if (wasKnown && wasUnlocked !== next.unlocked) {
      try {
        useFileStore().reload = true;
      } catch {
        /* fora da área de arquivos */
      }
    }
    schedule();
  };

  const refresh = (): Promise<VaultStatus | null> => {
    if (inFlight) return inFlight;
    inFlight = (async () => {
      try {
        const next = await getVaultStatus();
        applyStatus(next);
        return next;
      } catch {
        // Endpoint fora do ar/backend antigo: mantém o último estado
        // conhecido (ou nenhum, e a UI do cofre simplesmente não aparece).
        schedule();
        return status.value;
      } finally {
        inFlight = null;
      }
    })();
    return inFlight;
  };

  // Primeira leitura do status (deduplicada). A área de arquivos espera isto
  // antes de listar, pra não piscar erro/listagem com o cofre trancado.
  const ensureLoaded = async (): Promise<VaultStatus | null> => {
    if (status.value !== null) return status.value;
    return refresh();
  };

  const schedule = () => {
    if (!started) return;
    if (timer !== null) {
      window.clearTimeout(timer);
      timer = null;
    }
    timer = window.setTimeout(() => {
      now.value = Math.floor(Date.now() / 1000);
      if (document.visibilityState === "visible") {
        void refresh();
      } else {
        schedule();
      }
    }, VAULT_POLL_MS);
  };

  const start = () => {
    if (started) return;
    started = true;
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") void refresh();
    });
    void refresh();
  };

  const run = async <T>(action: string, fn: () => Promise<T>): Promise<T> => {
    busy.value = action;
    try {
      return await fn();
    } finally {
      if (busy.value === action) busy.value = null;
    }
  };

  const unlock = (password: string) =>
    run("unlock", async () => {
      const next = await unlockVault(password);
      applyStatus(next);
      return next;
    });

// Executa a ação; se o servidor pedir a senha (428), abre o modal,
  // desbloqueia (rate-limit do unlock vale) e repete a ação uma vez.
  // Senha errada propaga o 403 amigável do unlock.
  const withKey = async <T>(fn: () => Promise<T>): Promise<T> => {
    try {
      return await fn();
    } catch (err) {
      if (!isStatusError(err, 428)) throw err;
      const password = await askVaultPassword();
      if (!password) throw err;
      await unlock(password);
      return fn();
    }
  };

  const lock = () =>
    run("lock", async () => {
      const next = await lockVault();
      applyStatus(next);
      return next;
    });

  const remount = () =>
    run("remount", async () => {
      const next = await remountVault();
      applyStatus(next);
      return next;
    });

  const setAutoLockMinutes = (minutes: number) =>
    run("settings", async () => {
      const next = await updateVaultSettings(minutes);
      applyStatus(next);
      return next;
    });

  const loadProviders = async (): Promise<VaultProvider[]> => {
    loadingProviders.value = true;
    try {
      providers.value = await listVaultProviders();
      return providers.value;
    } finally {
      loadingProviders.value = false;
    }
  };

  const upsertProvider = (provider: VaultProvider) => {
    const idx = providers.value.findIndex((p) => p.id === provider.id);
    if (idx >= 0) {
      providers.value = providers.value.map((p) =>
        p.id === provider.id ? provider : p
      );
    } else {
      providers.value = [...providers.value, provider];
    }
  };

  const addProvider = (payload: CreateProviderPayload) =>
    run("provider-create", async () => {
      const created = await withKey(() => createVaultProvider(payload));
      upsertProvider(created);
      void refresh(); // montagem/pasta nova pode ter subido
      return created;
    });

  const editProvider = (id: string, payload: UpdateProviderPayload) =>
    run("provider-update", async () => {
      const updated = await withKey(() => updateVaultProvider(id, payload));
      if (updated) {
        upsertProvider(updated);
      } else {
        await loadProviders();
      }
      void refresh();
      return updated;
    });

  const removeProvider = (id: string) =>
    run("provider-delete", async () => {
      await deleteVaultProvider(id);
      providers.value = providers.value.filter((p) => p.id !== id);
      void refresh();
    });

  const testProvider = (
    payload: TestProviderPayload
  ): Promise<TestProviderResult> =>
    run("provider-test", () => withKey(() => testVaultProvider(payload)));

  return {
    status,
    providers,
    loadingProviders,
    busy,
    enabled,
    unlocked,
    mounted,
    locked,
    minutesUntilAutoLock,
    start,
    refresh,
    ensureLoaded,
    unlock,
    lock,
    remount,
    setAutoLockMinutes,
    loadProviders,
    addProvider,
    editProvider,
    removeProvider,
    testProvider,
    withKey,
    passwordPromptOpen,
    answerVaultPassword,
  };
});
