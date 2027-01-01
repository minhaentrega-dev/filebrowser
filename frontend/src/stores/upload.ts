import { defineStore } from "pinia";
import { useFileStore } from "./file";
import { files as api } from "@/api";
import buttons from "@/utils/buttons";
import { computed, inject, markRaw, ref } from "vue";
import * as tus from "@/api/tus";

// TODO: make this into a user setting
const UPLOADS_LIMIT = 5;

const beforeUnload = (event: Event) => {
  event.preventDefault();
  // To remove >> is deprecated
  // event.returnValue = "";
};

export interface PendingResume {
  path: string;
  name: string;
  size: number;
  lastModified: number;
  overwrite: boolean;
}

export const useUploadStore = defineStore("upload", () => {
  const $showError = inject<IToastError>("$showError")!;

  let progressInterval: number | null = null;

  //
  // STATE
  //

  const allUploads = ref<Upload[]>([]);
  const activeUploads = ref<Set<Upload>>(new Set());
  const lastUpload = ref<number>(-1);
  const totalBytes = ref<number>(0);
  const sentBytes = ref<number>(0);
  // Feedback imediato: enquanto enumera a seleção e checa conflitos no
  // servidor (pode demorar em pasta/destino grande), o card de upload já
  // aparece como "preparando" em vez de nada acontecer na tela.
  const preparing = ref<{ count: number; totalBytes: number } | null>(null);

  // Retomada após recarregar a página: metadados da fila pendente ficam no
  // localStorage; o tus guarda o fingerprint (offset no servidor). O
  // navegador não deixa guardar os File sem nova seleção, então ao voltar
  // mostramos os pendentes e pedimos um clique pra re-selecionar os mesmos
  // arquivos — o envio continua do byte exato via tus.
  const RESUME_KEY = "minhanuvem.pendingUploads";
  const loadPending = (): PendingResume[] => {
    try {
      return JSON.parse(localStorage.getItem(RESUME_KEY) || "[]");
    } catch {
      return [];
    }
  };
  const pendingResume = ref<PendingResume[]>(loadPending());
  const persistPending = () => {
    const items: PendingResume[] = [];
    for (const u of allUploads.value) {
      if (u.type !== "dir" && u.file) {
        items.push({
          path: u.path,
          name: u.name,
          size: u.file.size,
          lastModified: u.file.lastModified,
          overwrite: u.overwrite,
        });
      }
    }
    try {
      if (items.length) localStorage.setItem(RESUME_KEY, JSON.stringify(items));
      else localStorage.removeItem(RESUME_KEY);
    } catch {
      /* fila gigante pode estourar a cota: segue sem persistir */
    }
  };
  const resumeWithFiles = (files: FileList | File[]): number => {
    const byKey = new Map<string, File>();
    for (const file of Array.from(files)) {
      byKey.set(`${file.name}:${file.size}:${file.lastModified}`, file);
      byKey.set(`${file.name}:${file.size}`, file);
    }
    let resumed = 0;
    const remaining: PendingResume[] = [];
    for (const item of pendingResume.value) {
      const file =
        byKey.get(`${item.name}:${item.size}:${item.lastModified}`) ||
        byKey.get(`${item.name}:${item.size}`);
      if (file) {
        upload(item.path, item.name, file, item.overwrite, "blob" as ResourceType);
        resumed++;
      } else {
        remaining.push(item);
      }
    }
    pendingResume.value = remaining;
    if (!remaining.length) localStorage.removeItem(RESUME_KEY);
    return resumed;
  };
  const dismissResume = () => {
    pendingResume.value = [];
    localStorage.removeItem(RESUME_KEY);
  };
  let preparingToken = 0;
  let preparingAbortedToken = -1;

  const beginPreparing = (count = 0, bytes = 0): number => {
    preparingToken++;
    preparing.value = { count, totalBytes: bytes };
    buttons.loading("upload");
    return preparingToken;
  };

  const updatePreparing = (count: number, bytes?: number) => {
    if (preparing.value === null) return;
    preparing.value = {
      count,
      totalBytes: bytes ?? preparing.value.totalBytes,
    };
  };

  // Retorna false se o usuário abortou durante a preparação: o chamador
  // deve desistir de iniciar o upload.
  const endPreparing = (token: number): boolean => {
    if (token === preparingToken) preparing.value = null;
    return token !== preparingAbortedToken;
  };

  //
  // ACTIONS
  //

  const upload = (
    path: string,
    name: string,
    file: File | null,
    overwrite: boolean,
    type: ResourceType
  ) => {
    if (!hasActiveUploads() && !hasPendingUploads()) {
      window.addEventListener("beforeunload", beforeUnload);
      buttons.loading("upload");
    }

    const upload: Upload = {
      path,
      name,
      file,
      overwrite,
      type,
      totalBytes: file?.size || 1,
      sentBytes: 0,
      // Stores rapidly changing sent bytes value without causing component re-renders
      rawProgress: markRaw({
        sentBytes: 0,
      }),
    };

    totalBytes.value += upload.totalBytes;
    allUploads.value.push(upload);
    persistPending();

    processUploads();
  };

  const abort = () => {
    if (preparing.value !== null) {
      preparingAbortedToken = preparingToken;
      preparing.value = null;
    }
    // Resets the state by preventing the processing of the remaning uploads
    lastUpload.value = Infinity;
    tus.abortAllUploads();
    dismissResume();
  };

  //
  // GETTERS
  //

  // Fila ainda não iniciada (acima do limite de simultâneos): visível no
  // card pra pasta grande não parecer travada nos primeiros arquivos.
  const queuedUploads = computed(() =>
    allUploads.value.slice(lastUpload.value + 1)
  );

  const pendingUploadCount = computed(
    () =>
      allUploads.value.length -
      (lastUpload.value + 1) +
      activeUploads.value.size
  );

  //
  // PRIVATE FUNCTIONS
  //

  const hasActiveUploads = () => activeUploads.value.size > 0;

  const hasPendingUploads = () =>
    allUploads.value.length > lastUpload.value + 1;

  const isActiveUploadsOnLimit = () => activeUploads.value.size < UPLOADS_LIMIT;

  const processUploads = async () => {
    if (!hasActiveUploads() && !hasPendingUploads()) {
      const fileStore = useFileStore();
      window.removeEventListener("beforeunload", beforeUnload);
      buttons.success("upload");
      reset();
      fileStore.reload = true;
    }

    if (isActiveUploadsOnLimit() && hasPendingUploads()) {
      if (progressInterval === null) {
        // Update the state in a fixed time interval. Guard on the handle, not
        // on the active count: this runs again every time the queue drains to
        // zero with work still pending, and reassigning would leak the timer.
        progressInterval = window.setInterval(syncState, 1000);
      }

      const upload = nextUpload();
      let succeeded = true;

      if (upload.type === "dir") {
        await api.post(upload.path).catch((err) => {
          succeeded = false;
          $showError(err);
        });
      } else {
        const onUpload = (event: ProgressEvent) => {
          upload.rawProgress.sentBytes = event.loaded;
        };

        await api
          .post(upload.path, upload.file!, upload.overwrite, onUpload)
          .catch((err) => {
            succeeded = false;
            if (err.message !== "Upload aborted") $showError(err);
          });
      }

      finishUpload(upload, succeeded);
    }
  };

  const nextUpload = (): Upload => {
    lastUpload.value++;

    const upload = allUploads.value[lastUpload.value];
    activeUploads.value.add(upload);

    return upload;
  };

  const finishUpload = (upload: Upload, succeeded: boolean) => {
    if (succeeded) {
      sentBytes.value += upload.totalBytes - upload.sentBytes;
      upload.sentBytes = upload.totalBytes;
    } else {
      // Credit only what actually reached the server and drop the rest from the
      // total. Counting a failed upload as fully sent makes the bar report 100%
      // while nothing was written, which reads as success.
      sentBytes.value += upload.rawProgress.sentBytes - upload.sentBytes;
      totalBytes.value -= upload.totalBytes - upload.rawProgress.sentBytes;
      upload.sentBytes = upload.rawProgress.sentBytes;
    }
    upload.file = null;
    persistPending();
    activeUploads.value.delete(upload);
    processUploads();
  };

  const syncState = () => {
    for (const upload of activeUploads.value) {
      sentBytes.value += upload.rawProgress.sentBytes - upload.sentBytes;
      upload.sentBytes = upload.rawProgress.sentBytes;
    }
  };

  const reset = () => {
    if (progressInterval !== null) {
      clearInterval(progressInterval);
      progressInterval = null;
    }

    allUploads.value = [];
    activeUploads.value = new Set();
    lastUpload.value = -1;
    totalBytes.value = 0;
    sentBytes.value = 0;
  };

  return {
    // STATE
    activeUploads,
    queuedUploads,
    preparing,
    totalBytes,
    sentBytes,

    // ACTIONS
    upload,
    abort,
    pendingResume,
    resumeWithFiles,
    dismissResume,
    beginPreparing,
    updatePreparing,
    endPreparing,

    // GETTERS
    pendingUploadCount,
  };
});
