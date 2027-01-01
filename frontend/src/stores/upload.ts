import { defineStore } from "pinia";
import { useFileStore } from "./file";
import { files as api } from "@/api";
import buttons from "@/utils/buttons";
import { computed, inject, ref, shallowRef, triggerRef } from "vue";
import * as tus from "@/api/tus";

// TODO: make this into a user setting
const UPLOADS_LIMIT = 5;
// Teto de itens retidos na fila: o produtor (enumeração da pasta) espera
// a fila drenar antes de enfileirar mais. Sem isso, pasta de 100 mil
// arquivos retinha 100 mil File + objetos reativos Vue na memória
// (Firefox chegou a 9 GB e a aba congelou).
export const QUEUE_HIGH_WATER = 2000;
export const QUEUE_LOW_WATER = 1000;

const beforeUnload = (event: Event) => {
  event.preventDefault();
};

export interface PendingResume {
  path: string;
  name: string;
  size: number;
  lastModified: number;
  overwrite: boolean;
}

export interface EnqueueEntry {
  path: string;
  name: string;
  file: File | null;
  overwrite: boolean;
  type: ResourceType;
  skipExisting?: boolean;
}

// ---------------------------------------------------------------------------
// Persistência da fila pendente (retomada após recarregar).
// IndexedDB, um registro por arquivo, escrita/leitura em lotes assíncronos.
// Antes era localStorage com JSON.stringify da fila INTEIRA a cada arquivo
// enfileirado/concluído: O(n²) síncrono — com 104 mil arquivos isso sozinho
// congelava a main thread e gerava GBs de lixo pra GC.
// ---------------------------------------------------------------------------
const IDB_NAME = "minhanuvem";
const IDB_STORE = "pendingUploads";
const LEGACY_RESUME_KEY = "minhanuvem.pendingUploads";

function idbOpen(): Promise<IDBDatabase | null> {
  return new Promise((resolve) => {
    try {
      const req = indexedDB.open(IDB_NAME, 1);
      req.onupgradeneeded = () => {
        req.result.createObjectStore(IDB_STORE, { keyPath: "path" });
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

async function idbWrite(
  mode: "put" | "delete" | "clear",
  items: PendingResume[] | string[]
): Promise<void> {
  const db = await idbOpen();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, "readwrite");
      const store = tx.objectStore(IDB_STORE);
      if (mode === "clear") store.clear();
      else if (mode === "put")
        for (const item of items as PendingResume[]) store.put(item);
      else for (const path of items as string[]) store.delete(path);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
      tx.onabort = () => resolve();
    } catch {
      resolve();
    }
  });
  db.close();
}

async function idbLoadAll(): Promise<PendingResume[]> {
  const db = await idbOpen();
  if (!db) return [];
  const items = await new Promise<PendingResume[]>((resolve) => {
    try {
      const req = db
        .transaction(IDB_STORE, "readonly")
        .objectStore(IDB_STORE)
        .getAll();
      req.onsuccess = () => resolve(req.result as PendingResume[]);
      req.onerror = () => resolve([]);
    } catch {
      resolve([]);
    }
  });
  db.close();
  return items;
}

export const useUploadStore = defineStore("upload", () => {
  const $showError = inject<IToastError>("$showError")!;

  let progressInterval: number | null = null;

  //
  // STATE — fila grande NÃO é reativa: array comum + contadores.
  // Proxy reativo por item (104 mil) era caríssimo em memória/CPU.
  // A UI lê contadores e uma prévia limitada da fila.
  //
  let queue: Upload[] = [];
  let queueHead = 0; // próximo índice a iniciar
  const activeUploads = shallowRef<Set<Upload>>(new Set());
  const totalBytes = ref<number>(0);
  const sentBytes = ref<number>(0);
  const queuedCount = ref<number>(0);
  const doneCount = ref<number>(0);
  const skippedCount = ref<number>(0);
  const failedCount = ref<number>(0);
  const totalCount = ref<number>(0);
  // Prévia limitada (próximos 10) pra render; atualizada sob demanda.
  const queuedPreview = shallowRef<Upload[]>([]);
  let aborted = false;
  let batchActive = false;

  const preparing = ref<{
    count: number;
    total: number;
    totalBytes: number;
  } | null>(null);

  // Retomada após recarregar: metadados no IndexedDB + fingerprint tus
  // (offset no servidor). Navegador não guarda File sem nova seleção:
  // ao voltar, um clique re-selecionando continua do byte exato.
  const pendingResume = shallowRef<PendingResume[]>([]);
  void (async () => {
    let items = await idbLoadAll();
    if (items.length === 0) {
      // Migra a fila antiga do localStorage, se existir.
      try {
        const legacy = JSON.parse(
          localStorage.getItem(LEGACY_RESUME_KEY) || "[]"
        ) as PendingResume[];
        if (legacy.length > 0) {
          items = legacy;
          void idbWrite("put", legacy);
        }
        localStorage.removeItem(LEGACY_RESUME_KEY);
      } catch {
        /* sem legado */
      }
    }
    // Só mostra pendentes se não há envio rolando nesta sessão.
    if (!batchActive) pendingResume.value = items;
  })();

  // Remoções da persistência agrupadas (flush a cada 2s ou 1000 itens).
  let pendingDeletes: string[] = [];
  let deleteTimer: number | null = null;
  const flushDeletes = () => {
    if (deleteTimer !== null) {
      clearTimeout(deleteTimer);
      deleteTimer = null;
    }
    if (pendingDeletes.length === 0) return;
    const paths = pendingDeletes;
    pendingDeletes = [];
    void idbWrite("delete", paths);
  };
  const scheduleDelete = (path: string) => {
    pendingDeletes.push(path);
    if (pendingDeletes.length >= 1000) flushDeletes();
    else if (deleteTimer === null)
      deleteTimer = window.setTimeout(flushDeletes, 2000);
  };

  const refreshQueueView = () => {
    queuedCount.value = queue.length - queueHead;
    queuedPreview.value = queue.slice(queueHead, queueHead + 10);
  };

  let preparingToken = 0;
  let preparingAbortedToken = -1;

  const beginPreparing = (total = 0): number => {
    preparingToken++;
    preparing.value = { count: 0, total, totalBytes: 0 };
    buttons.loading("upload");
    return preparingToken;
  };

  const updatePreparing = (count: number, bytes?: number) => {
    if (preparing.value === null) return;
    preparing.value = {
      count,
      total: preparing.value.total,
      totalBytes: bytes ?? preparing.value.totalBytes,
    };
  };

  const endPreparing = (token: number): boolean => {
    if (token === preparingToken) preparing.value = null;
    maybeFinishBatch();
    return token !== preparingAbortedToken;
  };

  const isPreparingAborted = (token: number) => token === preparingAbortedToken;

  //
  // ACTIONS
  //

  const enqueueMany = (entries: EnqueueEntry[]) => {
    if (entries.length === 0) return;
    if (!batchActive) {
      batchActive = true;
      aborted = false;
      window.addEventListener("beforeunload", beforeUnload);
      buttons.loading("upload");
    }
    const persist: PendingResume[] = [];
    for (const e of entries) {
      const upload: Upload = {
        path: e.path,
        name: e.name,
        file: e.file,
        overwrite: e.overwrite,
        skipExisting: e.skipExisting ?? false,
        type: e.type,
        totalBytes: e.file?.size || 1,
        sentBytes: 0,
        rawProgress: { sentBytes: 0 },
      };
      totalBytes.value += upload.totalBytes;
      totalCount.value++;
      queue.push(upload);
      if (e.type !== "dir" && e.file) {
        persist.push({
          path: e.path,
          name: e.name,
          size: e.file.size,
          lastModified: e.file.lastModified,
          overwrite: e.overwrite,
        });
      }
    }
    if (persist.length > 0) void idbWrite("put", persist);
    refreshQueueView();
    processUploads();
  };

  const upload = (
    path: string,
    name: string,
    file: File | null,
    overwrite: boolean,
    type: ResourceType
  ) => enqueueMany([{ path, name, file, overwrite, type }]);

  // Backpressure pro produtor: espera a fila cair abaixo do teto.
  // Retorna false se abortaram no meio.
  const waitForQueueRoom = async (token: number): Promise<boolean> => {
    while (queue.length - queueHead > QUEUE_HIGH_WATER) {
      if (isPreparingAborted(token) || aborted) return false;
      await new Promise((r) => setTimeout(r, 250));
      if (queue.length - queueHead <= QUEUE_LOW_WATER) break;
    }
    return !isPreparingAborted(token) && !aborted;
  };

  const resumeWithFiles = (files: FileList | File[]): number => {
    // Casa por caminho relativo (quando disponível) e por nome+tamanho+data.
    const byRelPath = new Map<string, File>();
    const byKey = new Map<string, File>();
    for (const file of Array.from(files)) {
      byKey.set(`${file.name}:${file.size}:${file.lastModified}`, file);
      if (!byKey.has(`${file.name}:${file.size}`))
        byKey.set(`${file.name}:${file.size}`, file);
      const rel = (file as File).webkitRelativePath;
      if (rel) byRelPath.set(rel, file);
    }
    const entries: EnqueueEntry[] = [];
    const remaining: PendingResume[] = [];
    for (const item of pendingResume.value) {
      let file: File | undefined;
      // item.path é URL-encoded; o sufixo decodificado casa com o
      // webkitRelativePath da pasta re-selecionada.
      try {
        const parts = decodeURIComponent(item.path).split("/");
        for (let i = 0; i < parts.length && !file; i++) {
          file = byRelPath.get(parts.slice(i).join("/"));
        }
      } catch {
        /* path malformado: cai pro casamento por nome */
      }
      file ??=
        byKey.get(`${item.name}:${item.size}:${item.lastModified}`) ||
        byKey.get(`${item.name}:${item.size}`);
      if (file) {
        entries.push({
          path: item.path,
          name: item.name,
          file,
          overwrite: item.overwrite,
          type: "blob" as ResourceType,
          skipExisting: !item.overwrite,
        });
      } else {
        remaining.push(item);
      }
    }
    pendingResume.value = remaining;
    if (remaining.length === 0) void idbWrite("clear", []);
    // Enfileira em lotes pra não travar se forem dezenas de milhares.
    void (async () => {
      for (let i = 0; i < entries.length; i += 500) {
        while (queuedCount.value > QUEUE_HIGH_WATER && !aborted) {
          await new Promise((r) => setTimeout(r, 250));
        }
        if (aborted) break;
        enqueueMany(entries.slice(i, i + 500));
        await new Promise((r) => setTimeout(r, 0));
      }
    })();
    return entries.length;
  };

  const dismissResume = () => {
    pendingResume.value = [];
    void idbWrite("clear", []);
    try {
      localStorage.removeItem(LEGACY_RESUME_KEY);
    } catch {
      /* ignore */
    }
  };

  const abort = () => {
    if (preparing.value !== null) {
      preparingAbortedToken = preparingToken;
      preparing.value = null;
    }
    aborted = true;
    // Solta a fila inteira (File refs inclusos) na hora.
    queue = [];
    queueHead = 0;
    refreshQueueView();
    tus.abortAllUploads();
    dismissResume();
    maybeFinishBatch();
  };

  //
  // GETTERS
  //

  const pendingUploadCount = computed(
    () => queuedCount.value + activeUploads.value.size
  );

  //
  // PRIVATE
  //

  const hasPending = () => queueHead < queue.length;

  const processUploads = () => {
    while (
      !aborted &&
      activeUploads.value.size < UPLOADS_LIMIT &&
      hasPending()
    ) {
      if (progressInterval === null) {
        progressInterval = window.setInterval(syncState, 1000);
      }
      const upload = queue[queueHead++];
      activeUploads.value.add(upload);
      triggerRef(activeUploads);
      refreshQueueView();
      void runUpload(upload);
    }
    maybeFinishBatch();
  };

  const runUpload = async (upload: Upload) => {
    let succeeded = true;
    let skipped = false;
    try {
      if (upload.type === "dir") {
        await api.post(upload.path);
      } else {
        await api.post(
          upload.path,
          upload.file!,
          upload.overwrite,
          (event: ProgressEvent) => {
            upload.rawProgress.sentBytes = event.loaded;
          }
        );
      }
    } catch (err: any) {
      const status = err?.status ?? (err?.message === "409" ? 409 : 0);
      if (status === 409 && upload.skipExisting) {
        // Já existe no destino e a política é pular: não é erro.
        skipped = true;
      } else if (upload.type === "dir" && status === 409) {
        skipped = true; // pasta já existe: merge silencioso
      } else {
        succeeded = false;
        if (err?.message !== "Upload aborted" && failedCount.value < 3) {
          $showError(err);
        }
      }
    }
    finishUpload(upload, succeeded, skipped);
  };

  const finishUpload = (
    upload: Upload,
    succeeded: boolean,
    skipped: boolean
  ) => {
    if (succeeded || skipped) {
      sentBytes.value += upload.totalBytes - upload.sentBytes;
      upload.sentBytes = upload.totalBytes;
      if (skipped) skippedCount.value++;
      else doneCount.value++;
    } else {
      sentBytes.value += upload.rawProgress.sentBytes - upload.sentBytes;
      totalBytes.value -= upload.totalBytes - upload.rawProgress.sentBytes;
      upload.sentBytes = upload.rawProgress.sentBytes;
      failedCount.value++;
    }
    upload.file = null; // solta o File já
    scheduleDelete(upload.path);
    activeUploads.value.delete(upload);
    triggerRef(activeUploads);

    // Poda o prefixo concluído da fila: memória não cresce com o lote.
    if (queueHead > 2000 && activeUploads.value.size < UPLOADS_LIMIT) {
      const keepFrom = Math.max(0, queueHead - UPLOADS_LIMIT);
      if (keepFrom > 0) {
        queue = queue.slice(keepFrom);
        queueHead -= keepFrom;
      }
    }
    refreshQueueView();
    processUploads();
  };

  const syncState = () => {
    for (const upload of activeUploads.value) {
      sentBytes.value += upload.rawProgress.sentBytes - upload.sentBytes;
      upload.sentBytes = upload.rawProgress.sentBytes;
    }
    // Força re-render dos itens ativos (objetos não-reativos).
    triggerRef(activeUploads);
  };

  const maybeFinishBatch = () => {
    if (!batchActive) return;
    if (activeUploads.value.size > 0 || hasPending()) return;
    if (preparing.value !== null) return; // produtor ainda enfileirando
    batchActive = false;
    window.removeEventListener("beforeunload", beforeUnload);
    buttons.success("upload");
    flushDeletes();
    if (progressInterval !== null) {
      clearInterval(progressInterval);
      progressInterval = null;
    }
    queue = [];
    queueHead = 0;
    refreshQueueView();
    totalBytes.value = 0;
    sentBytes.value = 0;
    // Contadores finais ficam visíveis até o próximo lote começar;
    // zera só quando um novo lote enfileira (ver enqueueMany via totalCount).
    const fileStore = useFileStore();
    fileStore.reload = true;
  };

  // Novo lote depois de um concluído: zera contadores na primeira entrada.
  const origEnqueueMany = enqueueMany;
  const enqueueManyResetting = (entries: EnqueueEntry[]) => {
    if (!batchActive && totalCount.value > 0 && entries.length > 0) {
      totalCount.value = 0;
      doneCount.value = 0;
      skippedCount.value = 0;
      failedCount.value = 0;
    }
    origEnqueueMany(entries);
  };

  return {
    // STATE
    activeUploads,
    queuedPreview,
    queuedCount,
    doneCount,
    skippedCount,
    failedCount,
    totalCount,
    preparing,
    totalBytes,
    sentBytes,
    pendingResume,

    // ACTIONS
    upload,
    enqueueMany: enqueueManyResetting,
    waitForQueueRoom,
    abort,
    resumeWithFiles,
    dismissResume,
    beginPreparing,
    updatePreparing,
    endPreparing,
    isPreparingAborted,

    // GETTERS
    pendingUploadCount,
  };
});
