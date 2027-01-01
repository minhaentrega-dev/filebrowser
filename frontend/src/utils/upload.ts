import { useLayoutStore } from "@/stores/layout";
import { useUploadStore, type EnqueueEntry } from "@/stores/upload";
import url from "@/utils/url";
import { files as api } from "@/api";
import { removePrefix } from "@/api/utils";
import buttons from "@/utils/buttons";

/**
 * Chave de conflito: caminho cru (não codificado) relativo ao destino.
 * `fullPath` em upload de pasta/drag&drop, `name` nos demais casos.
 * Nunca usar `item.to` (URL-encoded) — perderia conflitos com espaços/#.
 */
function conflictKey(item: UploadEntry): string {
  return (item.fullPath || item.name).replace(/^\/+/, "");
}

type ServerConflictEntry = {
  path: string;
  name: string;
  size: number;
  modified: string;
  isDir?: boolean;
};

function conflictPath(entry: ServerConflictEntry): string {
  return entry.path.replace(/\\/g, "/");
}

function decodePath(path: string): string {
  return path
    .split("/")
    .map((segment) => {
      try {
        return decodeURIComponent(segment);
      } catch {
        return segment;
      }
    })
    .join("/");
}

function buildConflictMap(
  serverEntries: ServerConflictEntry[],
  basePath: string,
  includeDirectories: boolean
): Map<string, ServerConflictEntry> {
  const serverMap = new Map<string, ServerConflictEntry>();
  const normBase = decodePath(removePrefix(basePath)).replace(/\/+$/, "");
  for (const entry of serverEntries) {
    const path = conflictPath(entry);
    const key = includeDirectories
      ? entry.name
      : path.startsWith(normBase)
        ? path.slice(normBase.length)
        : path;
    serverMap.set(key.replace(/^\/+/, ""), entry);
  }
  return serverMap;
}

/**
 * Conflitos de nível superior apenas, com UMA listagem do destino.
 *
 * NUNCA varrer recursivamente a árvore do destino antes de enviar:
 * com a pasta já existente num mount rclone (104 mil arquivos), a
 * varredura levava minutos/horas, nada era enviado e a aba parecia
 * congelada (e comia GBs de RAM com a listagem inteira em memória).
 * Upload de pasta pra destino existente usa política única
 * (pular existentes / sobrescrever) decidida antes, e o 409 por
 * arquivo no envio resolve o resto — ver startUpload*.
 */
export async function checkConflict(
  files: UploadList,
  basePath: string,
  includeDirectories = false
): Promise<ConflictingResource[]> {
  if (files.length === 0) return [];

  let items: ServerConflictEntry[];
  try {
    const destination = await api.fetch(basePath);
    items = destination.items ?? [];
  } catch {
    return [];
  }

  const serverMap = buildConflictMap(items, basePath, includeDirectories);
  const conflicts: ConflictingResource[] = [];
  files.forEach((file, index) => {
    if (file.isDir && !includeDirectories) return;
    const key = conflictKey(file);
    // Aninhado: conflito resolvido pela política + 409 no envio.
    if (!includeDirectories && key.includes("/")) return;
    const server = serverMap.get(key);
    if (!server) return;
    conflicts.push({
      index,
      name: conflictPath(server),
      origin: { lastModified: file.file?.lastModified, size: file.size },
      dest: { lastModified: server.modified, size: server.size },
      checked: ["origin"],
      isSmallerOnServer: file.size > server.size,
    });
  });
  return conflicts;
}

/** Quais pastas de topo já existem no destino (uma listagem só). */
export async function existingTopDirs(
  basePath: string,
  topSegments: string[]
): Promise<string[]> {
  try {
    const destination = await api.fetch(basePath);
    const items: ServerConflictEntry[] = destination.items ?? [];
    const tops = new Set(topSegments);
    return items
      .filter((item) => item.isDir && tops.has(item.name))
      .map((item) => item.name);
  } catch {
    return [];
  }
}

export type FolderPolicy = "skip" | "overwrite";

/** Pergunta a política pra pasta que já existe no destino. */
export function askFolderPolicy(names: string[]): Promise<FolderPolicy | null> {
  const layoutStore = useLayoutStore();
  return new Promise((resolve) => {
    let settled = false;
    const settle = (value: FolderPolicy | null) => {
      if (!settled) {
        settled = true;
        resolve(value);
      }
    };
    layoutStore.showHover({
      prompt: "folder-exists",
      props: { names },
      confirm: (_event: Event, choice: FolderPolicy) => {
        layoutStore.closeHovers();
        settle(choice);
      },
      close: async () => {
        settle(null);
        return "";
      },
    });
  });
}

const yieldToUI = () =>
  new Promise<void>((resolve) => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => resolve();
    channel.port2.postMessage(null);
  });

function detectType(mimetype: string): ResourceType {
  if (mimetype.startsWith("video")) return "video";
  if (mimetype.startsWith("audio")) return "audio";
  if (mimetype.startsWith("image")) return "image";
  if (mimetype.startsWith("pdf")) return "pdf";
  if (mimetype.startsWith("text")) return "text";
  return "blob";
}

function toEnqueueEntry(
  file: UploadEntry,
  base: string,
  overwrite: boolean,
  skipExisting: boolean
): EnqueueEntry {
  let path = base;
  if (file.fullPath !== undefined) {
    path += url.encodePath(file.fullPath);
  } else {
    path += url.encodeRFC5987ValueChars(file.name);
  }
  if (file.isDir) path += "/";
  return {
    path,
    name: file.name,
    file: file.file ?? null,
    overwrite: file.overwrite || overwrite,
    skipExisting,
    type: file.isDir ? "dir" : detectType((file.file as File).type),
  };
}

/**
 * Enfileira uma lista já coletada em lotes, cedendo a UI entre eles.
 * (Antes: um upload() por arquivo, cada um persistindo a fila inteira
 * no localStorage — O(n²) que congelava a aba em pasta grande.)
 */
export async function handleFiles(
  files: UploadList,
  base: string,
  overwrite = false,
  skipExisting = false
) {
  const uploadStore = useUploadStore();
  useLayoutStore().closeHovers();
  for (let i = 0; i < files.length; i += 500) {
    const chunk = files
      .slice(i, i + 500)
      .map((f) => toEnqueueEntry(f, base, overwrite, skipExisting));
    uploadStore.enqueueMany(chunk);
    if (i + 500 < files.length) await yieldToUI();
  }
}

/**
 * Upload a partir do seletor (arquivos ou pasta) em streaming:
 * enumera e enfileira em lotes com backpressure — os primeiros
 * arquivos começam a enviar em segundos e a memória fica contida
 * mesmo com 100 mil+ arquivos. Nada de coletar tudo antes.
 */
export async function startUploadFromFileList(
  files: FileList,
  base: string
): Promise<void> {
  const uploadStore = useUploadStore();
  const layoutStore = useLayoutStore();
  if (files.length === 0) return;

  const folderUpload = !!files[0]?.webkitRelativePath;
  const prep = uploadStore.beginPreparing(files.length);

  let overwrite = false;
  let skipExisting = true;

  if (folderUpload) {
    const top = files[0].webkitRelativePath.split("/")[0];
    const existing = await existingTopDirs(base, [top]);
    if (uploadStore.isPreparingAborted(prep)) return;
    if (existing.length > 0) {
      buttons.done("upload");
      const policy = await askFolderPolicy(existing);
      if (policy === null || uploadStore.isPreparingAborted(prep)) {
        uploadStore.endPreparing(prep);
        return;
      }
      overwrite = policy === "overwrite";
      skipExisting = policy === "skip";
      buttons.loading("upload");
    }
  } else if (files.length <= 5000) {
    // Arquivos soltos: modal de conflito clássico (listagem de topo).
    const entries = await collectUploadFiles(files, (count, bytes) =>
      uploadStore.updatePreparing(count, bytes)
    );
    const conflict = await checkConflict(entries, base);
    if (!uploadStore.endPreparing(prep)) return;
    if (conflict.length > 0) {
      buttons.done("upload");
      layoutStore.showHover({
        prompt: "resolve-conflict",
        props: { conflict, isUploadAction: true },
        confirm: (event: Event, result: Array<ConflictingResource>) => {
          event.preventDefault();
          layoutStore.closeHovers();
          for (let i = result.length - 1; i >= 0; i--) {
            const item = result[i];
            if (item.checked.length == 2) continue;
            else if (item.checked.length == 1 && item.checked[0] == "origin")
              entries[item.index].overwrite = true;
            else entries.splice(item.index, 1);
          }
          if (entries.length > 0) void handleFiles(entries, base);
        },
      });
      return;
    }
    await handleFiles(entries, base);
    return;
  }

  // Streaming com backpressure.
  let totalBytes = 0;
  let chunk: EnqueueEntry[] = [];
  let sliceStart = performance.now();
  for (let i = 0; i < files.length; i++) {
    const file = files[i];
    totalBytes += file.size;
    chunk.push(
      toEnqueueEntry(
        {
          file,
          name: file.name,
          size: file.size,
          isDir: false,
          fullPath: folderUpload ? file.webkitRelativePath : undefined,
        },
        base,
        overwrite,
        skipExisting
      )
    );
    if (chunk.length >= 500) {
      uploadStore.enqueueMany(chunk);
      chunk = [];
      uploadStore.updatePreparing(i + 1, totalBytes);
      if (!(await uploadStore.waitForQueueRoom(prep))) {
        uploadStore.endPreparing(prep);
        return;
      }
      // Cede a UI se o lote demorou (enumeração lenta no Firefox).
      if (performance.now() - sliceStart > 12) {
        await yieldToUI();
        sliceStart = performance.now();
      }
    }
  }
  if (chunk.length > 0) uploadStore.enqueueMany(chunk);
  uploadStore.updatePreparing(files.length, totalBytes);
  uploadStore.endPreparing(prep);
}

/**
 * Drag & drop: varre as entradas e enfileira em lotes conforme acha,
 * com a mesma política de pasta existente e backpressure.
 */
export async function startUploadFromDrop(
  dt: DataTransfer,
  base: string
): Promise<void> {
  const uploadStore = useUploadStore();
  const tops: string[] = [];
  const entries: FileSystemEntry[] = [];
  if (dt.items) {
    for (let i = 0; i < dt.items.length; i++) {
      const item = dt.items[i];
      if (item.kind === "file" && typeof item.webkitGetAsEntry === "function") {
        const entry = item.webkitGetAsEntry();
        if (entry) {
          entries.push(entry);
          if (entry.isDirectory) tops.push(entry.name);
        }
      }
    }
  }
  if (entries.length === 0) {
    if (dt.files.length > 0) await startUploadFromFileList(dt.files, base);
    return;
  }

  const prep = uploadStore.beginPreparing();
  let overwrite = false;
  let skipExisting = true;
  if (tops.length > 0) {
    const existing = await existingTopDirs(base, tops);
    if (uploadStore.isPreparingAborted(prep)) return;
    if (existing.length > 0) {
      buttons.done("upload");
      const policy = await askFolderPolicy(existing);
      if (policy === null || uploadStore.isPreparingAborted(prep)) {
        uploadStore.endPreparing(prep);
        return;
      }
      overwrite = policy === "overwrite";
      skipExisting = policy === "skip";
      buttons.loading("upload");
    }
  }

  let found = 0;
  let totalBytes = 0;
  let chunk: EnqueueEntry[] = [];
  const flush = async (): Promise<boolean> => {
    if (chunk.length === 0) return true;
    uploadStore.enqueueMany(chunk);
    chunk = [];
    uploadStore.updatePreparing(found, totalBytes);
    return uploadStore.waitForQueueRoom(prep);
  };

  await new Promise<void>((resolve) => {
    let reading = 0;
    let stopped = false;
    const maybeDone = () => {
      if (reading === 0) resolve();
    };
    const push = (entry: UploadEntry) => {
      found++;
      totalBytes += entry.size;
      chunk.push(toEnqueueEntry(entry, base, overwrite, skipExisting));
      if (chunk.length >= 500 && !stopped) {
        reading++;
        void flush().then((ok) => {
          if (!ok) stopped = true;
          reading--;
          maybeDone();
        });
      }
    };
    const readEntry = (entry: FileSystemEntry, directory = ""): void => {
      if (stopped) return;
      if (entry.isFile) {
        reading++;
        (entry as FileSystemFileEntry).file((file) => {
          reading--;
          if (!stopped) {
            push({
              file,
              name: file.name,
              size: file.size,
              isDir: false,
              fullPath: `${directory}${file.name}`,
            });
          }
          maybeDone();
        });
      } else if (entry.isDirectory) {
        push({
          isDir: true,
          size: 0,
          fullPath: `${directory}${entry.name}`,
          name: entry.name,
        });
        readReader(
          (entry as FileSystemDirectoryEntry).createReader(),
          `${directory}${entry.name}`
        );
      }
    };
    const readReader = (
      reader: FileSystemDirectoryReader,
      directory: string
    ): void => {
      reading++;
      reader.readEntries((batch) => {
        reading--;
        if (batch.length > 0 && !stopped) {
          const dir = directory.endsWith("/") ? directory : `${directory}/`;
          for (const entry of batch) readEntry(entry, dir);
          readReader(reader, dir);
        }
        maybeDone();
      });
    };
    for (const entry of entries) readEntry(entry);
    maybeDone();
  });

  await flush();
  uploadStore.updatePreparing(found, totalBytes);
  uploadStore.endPreparing(prep);
}

/**
 * Coleta a seleção em lotes cedendo a UI (usado só em lote pequeno,
 * caminho do modal de conflito de arquivos soltos).
 */
export async function collectUploadFiles(
  files: FileList,
  onProgress?: (count: number, totalBytes: number) => void
): Promise<UploadList> {
  const folderUpload = !!files[0]?.webkitRelativePath;
  const uploadFiles: UploadList = [];
  let totalBytes = 0;
  let sliceStart = performance.now();
  for (let i = 0; i < files.length; i++) {
    const file = files[i];
    totalBytes += file.size;
    uploadFiles.push({
      file,
      name: file.name,
      size: file.size,
      isDir: false,
      fullPath: folderUpload ? file.webkitRelativePath : undefined,
    });
    if (performance.now() - sliceStart > 12) {
      onProgress?.(uploadFiles.length, totalBytes);
      await yieldToUI();
      sliceStart = performance.now();
    }
  }
  onProgress?.(uploadFiles.length, totalBytes);
  return uploadFiles;
}
