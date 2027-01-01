<template>
  <div>
    <header-bar
      v-if="vaultLocked || error || fileStore.req?.type === undefined"
      showMenu
      showLogo
    />

    <vault-locked v-if="vaultLocked" />
    <template v-else>
      <breadcrumbs base="/files" />
      <errors v-if="error" :errorCode="error.status" />
      <component v-else-if="currentView" :is="currentView"></component>
      <div v-else>
        <h2 class="message delayed">
          <div class="spinner">
            <div class="bounce1"></div>
            <div class="bounce2"></div>
            <div class="bounce3"></div>
          </div>
          <span>{{ t("files.loading") }}</span>
        </h2>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  nextTick,
  onBeforeUnmount,
  onMounted,
  onUnmounted,
  ref,
  watch,
} from "vue";
import { files as api } from "@/api";
import { storeToRefs } from "pinia";
import { useFileStore } from "@/stores/file";
import { useLayoutStore } from "@/stores/layout";
import { useVaultStore } from "@/stores/vault";

import HeaderBar from "@/components/header/HeaderBar.vue";
import VaultLocked from "@/components/VaultLocked.vue";
import Breadcrumbs from "@/components/Breadcrumbs.vue";
import Errors from "@/views/Errors.vue";
import { useI18n } from "vue-i18n";
import { useRoute } from "vue-router";
import FileListing from "@/views/files/FileListing.vue";
import { StatusError } from "@/api/utils";
import { name } from "../utils/constants";
import { listingSignature } from "@/utils/listing";

const Editor = defineAsyncComponent(() => import("@/views/files/Editor.vue"));
const Preview = defineAsyncComponent(() => import("@/views/files/Preview.vue"));

const layoutStore = useLayoutStore();
const fileStore = useFileStore();
const vaultStore = useVaultStore();
const vaultLocked = computed(() => vaultStore.locked);

const { reload } = storeToRefs(fileStore);

const route = useRoute();

const { t } = useI18n({});

let fetchDataController = new AbortController();

const error = ref<StatusError | null>(null);

const currentView = computed(() => {
  if (fileStore.req?.type === undefined) {
    return null;
  }

  if (fileStore.req.isDir) {
    return FileListing;
  } else if (fileStore.req.extension.toLowerCase() === ".csv") {
    // CSV files use Preview for table view, unless ?edit=true
    if (route.query.edit === "true") {
      return Editor;
    }
    return Preview;
  } else if (
    fileStore.req.type === "text" ||
    fileStore.req.type === "textImmutable"
  ) {
    return Editor;
  } else {
    return Preview;
  }
});

// Listagem ao vivo: polling leve (12s, só aba visível, só pasta atual —
// nunca recursivo) + atualização imediata nos eventos locais (reload).
// Silenciosa: sem spinner, preserva seleção (updateRequest casa por URL),
// scroll, ordenação e busca; só re-renderiza se a assinatura mudar.
// Com modal aberto (renomear, apagar, busca...), adia até fechar.
const LIVE_REFRESH_MS = 12000;
let liveTimer: number | null = null;
let silentInFlight = false;
let silentDeferred = false;

const silentRefresh = async () => {
  if (vaultLocked.value) return;
  if (silentInFlight || layoutStore.loading || error.value) return;
  if (!fileStore.req?.isDir || document.visibilityState !== "visible")
    return;
  if (layoutStore.prompts.length > 0) {
    silentDeferred = true;
    return;
  }
  silentInFlight = true;
  const path = route.path;
  const scrollY = window.scrollY;
  const controller = new AbortController();
  try {
    const res = await api.fetch(path, controller.signal);
    // Navegou pra outro lugar ou abriu modal enquanto buscava: descarta/adia.
    if (route.path !== path || !res.isDir) return;
    if (layoutStore.prompts.length > 0) {
      silentDeferred = true;
      return;
    }
    if (
      listingSignature(res.items) ===
      listingSignature(fileStore.req?.items)
    ) {
      return; // nada mudou: não mexe na tela
    }
    fileStore.updateRequest(res);
    await nextTick();
    if (window.scrollY !== scrollY) window.scrollTo(0, scrollY);
  } catch {
    // Falha transitória (rede/mount): próximo polling tenta de novo,
    // sem derrubar a listagem atual.
  } finally {
    silentInFlight = false;
  }
};

// Define hooks
onMounted(() => {
  fetchData();
  fileStore.isFiles = true;
  window.addEventListener("keydown", keyEvent);
  document.addEventListener("visibilitychange", onVisibility);
  liveTimer = window.setInterval(() => void silentRefresh(), LIVE_REFRESH_MS);
});

const onVisibility = () => {
  if (document.visibilityState === "visible") void silentRefresh();
};

onBeforeUnmount(() => {
  window.removeEventListener("keydown", keyEvent);
  document.removeEventListener("visibilitychange", onVisibility);
  if (liveTimer !== null) window.clearInterval(liveTimer);
});

onUnmounted(() => {
  fileStore.isFiles = false;
  if (layoutStore.showShell) {
    layoutStore.toggleShell();
  }
  fileStore.updateRequest(null);
  fetchDataController.abort();
});

watch(route, () => {
  fetchData();
});
// Cofre trancou (manual, auto-lock ou outra sessão): sai da listagem e
// mostra a tela de desbloqueio. Destrancou: volta a listar sem recarregar.
watch(vaultLocked, (lockedNow) => {
  if (lockedNow) {
    error.value = null;
    layoutStore.loading = false;
    fetchDataController.abort();
  } else {
    fetchData();
  }
});
watch(reload, (newValue) => {
  if (!newValue) return;
  // Evento local (upload/job terminou, criar, renomear, apagar, ordenar):
  // se já estamos na listagem, atualiza silencioso na hora; senão, normal.
  if (fileStore.req?.isDir && !error.value) {
    fileStore.reload = false;
    void silentRefresh();
  } else {
    fetchData();
  }
});
// Modal fechou com atualização adiada: aplica agora.
watch(
  () => layoutStore.prompts.length,
  (len) => {
    if (len === 0 && silentDeferred) {
      silentDeferred = false;
      void silentRefresh();
    }
  }
);

// Define functions

const applyPreSelection = () => {
  const preselect = fileStore.preselect;
  fileStore.preselect = null;

  if (!fileStore.req?.isDir || fileStore.oldReq === null) return;

  let index = -1;
  if (preselect) {
    // Find item with the specified path
    index = fileStore.req.items.findIndex((item) => item.path === preselect);
  } else if (fileStore.oldReq.path.startsWith(fileStore.req.path)) {
    // Get immediate child folder of the previous path
    const name = fileStore.oldReq.path
      .substring(fileStore.req.path.length)
      .split("/")
      .shift();

    index = fileStore.req.items.findIndex(
      (val) => val.path == fileStore.req!.path + name
    );
  }

  if (index === -1) return;
  fileStore.selected.push(index);
};

const fetchData = async () => {
  // Com o cofre trancado a área de arquivos é a tela de desbloqueio;
  // espera o primeiro status pra não piscar erro/listagem antes dela.
  vaultStore.start();
  await vaultStore.ensureLoaded();
  if (vaultLocked.value) {
    error.value = null;
    layoutStore.loading = false;
    return;
  }
  // Reset view information.
  fileStore.reload = false;
  fileStore.selected = [];
  fileStore.multiple = false;
  layoutStore.closeHovers();

  // Set loading to true and reset the error.
  layoutStore.loading = true;
  error.value = null;

  let url = route.path;
  if (url === "") url = "/";
  if (url[0] !== "/") url = "/" + url;
  // Cancel the ongoing request
  fetchDataController.abort();
  fetchDataController = new AbortController();
  try {
    const res = await api.fetch(url, fetchDataController.signal);
    fileStore.updateRequest(res);
    document.title = `${res.name || t("sidebar.myFiles")} - ${t("files.files")} - ${name}`;
    layoutStore.loading = false;

    // Selects the post-reload target item or the previously visited child folder
    applyPreSelection();
  } catch (err) {
    if (err instanceof StatusError && err.is_canceled) {
      return;
    }
    if (err instanceof Error) {
      error.value = err;
    }
    layoutStore.loading = false;
  }
};
const keyEvent = (event: KeyboardEvent) => {
  if (event.key === "F1") {
    event.preventDefault();
    layoutStore.showHover("help");
  }
};
</script>
