<template>
  <div class="row" v-if="!layoutStore.loading">
    <div class="column import-column">
      <div class="card">
        <div class="card-title import-title">
          <h2>
            <i class="material-icons">cloud_download</i>
            {{ t("import.title") }}
          </h2>
          <button
            class="action"
            @click="loadProviders"
            :aria-label="t('import.reloadProviders')"
            :title="t('import.reloadProviders')"
          >
            <i class="material-icons">refresh</i>
          </button>
        </div>

        <div class="card-content">
          <p class="small">{{ t("import.description") }}</p>
          <p class="import-direction">
            <i class="material-icons">arrow_forward</i>
            <strong>{{ t("import.direction") }}</strong>
          </p>
          <p class="import-encrypted-hint">
            <i class="material-icons">lock</i>
            {{ t("import.encryptedHint") }}
          </p>

          <p v-if="connected" class="import-ok" role="status">
            {{ t("import.connected") }}
          </p>
          <p v-if="error" class="import-error" role="alert">{{ error }}</p>

          <div v-if="vaultStore.locked" class="import-locked">
            <p>
              <strong>{{ t("vault.lockedTitle") }}</strong> —
              {{ t("import.lockedHint") }}
            </p>
            <vault-unlock-form @unlocked="onUnlocked" />
          </div>

          <!-- Passo 1: origem -->
          <h3 class="import-step">{{ t("import.stepSource") }}</h3>
          <p v-if="vaultStore.loadingProviders" class="small">
            {{ t("files.loading") }}
          </p>
          <p v-else-if="sources.length === 0" class="small">
            {{ t("import.noProviders") }}
          </p>
          <div v-else class="import-providers">
            <div
              v-for="provider in sources"
              :key="provider.id"
              class="import-provider"
              :class="{
                'import-provider--selected': provider.id === providerId,
                'import-provider--disabled': !provider.enabled,
              }"
            >
              <button
                type="button"
                class="import-provider__select"
                :disabled="!provider.enabled"
                @click="selectProvider(provider)"
              >
                <i class="material-icons">{{ providerIcon(provider.type) }}</i>
                <span class="import-provider__main">
                  <strong>{{ provider.name }}</strong>
                  <span v-if="provider.temporary" class="import-badge">
                    {{ t("import.temporary") }}
                  </span>
                  <span class="import-provider__sub">
                    {{ providerTypeLabel(provider.type) }} ·
                    {{
                      provider.crypt
                        ? t("vault.encrypted")
                        : t("import.notEncrypted")
                    }}
                    <template v-if="!provider.enabled">
                      · {{ t("vault.enabledLabel") }}: {{ t("vault.no") }}
                    </template>
                  </span>
                </span>
                <i
                  v-if="provider.id === providerId"
                  class="material-icons import-provider__check"
                >
                  check_circle
                </i>
              </button>
              <button
                v-if="provider.temporary"
                type="button"
                class="button button--flat import-disconnect"
                :disabled="disconnectingId === provider.id"
                :aria-label="t('import.disconnect')"
                :title="t('import.disconnect')"
                @click="disconnect(provider)"
              >
                <i class="material-icons">link_off</i>
                {{ t("import.disconnect") }}
              </button>
            </div>
          </div>

          <!-- Conectar origem INLINE aqui mesmo (nada de mandar pra
               configurações, que é tela de destinos). -->
          <p>
            <button
              v-if="!formOpen"
              class="button button--flat"
              type="button"
              @click="openConnectForm"
            >
              <i class="material-icons import-inline-icon">add</i>
              {{ t("import.connectNew") }}
            </button>
            <small class="import-hint">{{ t("import.temporaryHint") }}</small>
          </p>
          <provider-form
            v-if="formOpen"
            :key="formKey"
            :provider="null"
            source-mode
            @saved="onSourceSaved"
            @oauth-started="onOAuthStarted"
            @cancel="formOpen = false"
          />

          <!-- Passo 2: navegar e selecionar -->
          <h3 class="import-step">{{ t("import.stepBrowse") }}</h3>
          <p v-if="!providerId" class="small">{{ t("import.pickSource") }}</p>
          <template v-else>
            <div class="import-breadcrumb">
              <button
                type="button"
                class="import-crumb"
                :disabled="currentPath === ''"
                @click="browse('')"
              >
                {{ selectedProvider?.name ?? t("import.root") }}
              </button>
              <template v-for="(crumb, i) in crumbs" :key="crumb.path">
                <span class="import-crumb-sep">/</span>
                <button
                  type="button"
                  class="import-crumb"
                  :disabled="i === crumbs.length - 1"
                  @click="browse(crumb.path)"
                >
                  {{ crumb.name }}
                </button>
              </template>
              <span class="import-selected-count">
                {{ t("import.selectedCount", { count: selected.size }) }}
                <button
                  v-if="selected.size > 0"
                  type="button"
                  class="button button--flat import-clear"
                  @click="clearSelection"
                >
                  {{ t("buttons.clearSelection") }}
                </button>
              </span>
            </div>

            <p v-if="browsing" class="small">{{ t("files.loading") }}</p>
            <div v-else-if="entries.length > 0" class="import-table-wrap">
              <table class="import-table">
                <tr>
                  <th>
                    <input
                      type="checkbox"
                      :checked="allInFolderSelected"
                      @change="toggleAllInFolder"
                      :aria-label="t('trash.selectAll')"
                    />
                  </th>
                  <th>{{ t("trash.name") }}</th>
                  <th>{{ t("trash.size") }}</th>
                  <th>{{ t("import.modified") }}</th>
                </tr>
                <tr v-for="entry in entries" :key="entry.path">
                  <td>
                    <input
                      type="checkbox"
                      :checked="selected.has(entry.path)"
                      @change="toggleEntry(entry.path)"
                      :aria-label="entry.name"
                    />
                  </td>
                  <td class="import-name">
                    <button
                      v-if="entry.isDir"
                      type="button"
                      class="import-dir"
                      @click="browse(entry.path)"
                    >
                      <i class="material-icons">folder</i> {{ entry.name }}
                    </button>
                    <span v-else>
                      <i class="material-icons">insert_drive_file</i>
                      {{ entry.name }}
                    </span>
                  </td>
                  <td>
                    {{
                      entry.isDir
                        ? "—"
                        : prettyBytes(entry.size, { binary: true })
                    }}
                  </td>
                  <td>{{ formatModTime(entry.modTime) }}</td>
                </tr>
              </table>
            </div>
            <h2 class="message" v-else>
              <i class="material-icons">folder_open</i>
              <span>{{ t("import.emptyFolder") }}</span>
            </h2>
          </template>

          <!-- Passo 3: destino e opções -->
          <h3 class="import-step">{{ t("import.stepDest") }}</h3>
          <p>
            <label for="import-dest">{{ t("import.destLabel") }}</label>
            <input
              id="import-dest"
              v-model="dest"
              class="input input--block"
              type="text"
              placeholder="/Importados"
              autocomplete="off"
            />
            <small class="import-hint">{{ t("import.destHint") }}</small>
          </p>
          <p v-if="destBlocker" class="import-warning" role="alert">
            <strong>{{ t("import.destNotEncryptedTitle") }}</strong>
            {{ t("import.destNotEncrypted", { provider: destBlocker.name }) }}
          </p>

          <fieldset class="import-mode">
            <legend>{{ t("import.modeLabel") }}</legend>
            <label class="import-mode__option">
              <input v-model="moveMode" type="radio" :value="false" />
              <span>
                <strong>{{ t("import.copy") }}</strong>
                <small class="import-hint">{{ t("import.copyHint") }}</small>
              </span>
            </label>
            <label class="import-mode__option">
              <input v-model="moveMode" type="radio" :value="true" />
              <span>
                <strong>{{ t("import.move") }}</strong>
                <small class="import-hint">{{ t("import.moveHint") }}</small>
              </span>
            </label>
          </fieldset>

          <div v-if="moveMode" class="import-warning" role="alert">
            <p>
              <strong>{{ t("import.moveWarningTitle") }}</strong>
              {{ t("import.moveWarning") }}
            </p>
            <p v-if="estimating" class="small">{{ t("import.estimating") }}</p>
            <p v-else-if="!estimate" class="small">
              {{ t("import.moveEstimateRequired") }}
            </p>
            <label v-else class="import-move-confirm">
              <input v-model="moveConfirmed" type="checkbox" />
              <span>
                {{
                  estimate.known
                    ? t("import.moveConfirm", {
                        files: estimate.files,
                        size: prettyBytes(estimate.bytes, { binary: true }),
                      })
                    : t("import.moveConfirmUnknown", {
                        files: estimate.files,
                      })
                }}
              </span>
            </label>
          </div>

          <p class="import-radios">
            <label>
              <input v-model="overwrite" type="radio" :value="false" />
              {{ t("import.skipExisting") }}
            </label>
            <label>
              <input v-model="overwrite" type="radio" :value="true" />
              {{ t("import.overwriteExisting") }}
            </label>
          </p>

          <p>
            <label for="import-bwlimit">{{ t("import.bwlimit") }}</label>
            <input
              id="import-bwlimit"
              v-model="bwlimit"
              class="input input--block"
              type="text"
              :placeholder="t('import.bwlimitPlaceholder')"
              autocomplete="off"
            />
            <small class="import-hint">{{ t("import.bwlimitHint") }}</small>
          </p>

          <p v-if="estimate" class="import-estimate" role="status">
            {{
              estimate.known
                ? t("import.estimateKnown", {
                    files: estimate.files,
                    size: prettyBytes(estimate.bytes, { binary: true }),
                  })
                : t("import.estimateUnknown", { files: estimate.files })
            }}
          </p>
          <p v-if="created" class="import-ok" role="status">
            {{ t(createdMove ? "import.createdMove" : "import.created") }}
            <button
              type="button"
              class="button button--flat import-clear"
              @click="jobsStore.refresh()"
            >
              {{ t("import.followJob") }}
            </button>
            <router-link
              class="button button--flat import-clear"
              :to="`/files${normalizedDest}`"
            >
              {{ t("import.openDest") }}
            </router-link>
          </p>

          <div class="import-actions">
            <button
              class="button"
              type="button"
              :disabled="!canEstimate || estimating"
              @click="runEstimate"
            >
              {{ estimating ? t("import.estimating") : t("import.estimate") }}
            </button>
            <button
              class="button import-confirm"
              type="button"
              :disabled="!canConfirm || creating"
              @click="confirmImport"
            >
              <i class="material-icons import-inline-icon">
                {{ moveMode ? "drive_file_move" : "cloud_download" }}
              </i>
              {{
                creating
                  ? t("import.creating")
                  : t(moveMode ? "import.confirmMove" : "import.confirm")
              }}
            </button>
          </div>
          <p v-if="vaultStore.locked" class="import-hint">
            {{ t("import.lockedConfirmHint") }}
          </p>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import prettyBytes from "pretty-bytes";
import VaultUnlockForm from "@/components/VaultUnlockForm.vue";
import ProviderForm from "@/components/settings/ProviderForm.vue";
import {
  browseImport,
  createImport,
  destCryptBlocker,
  estimateImport,
  type ImportEntry,
  type ImportEstimate,
} from "@/api/import";
import { vaultErrorMessage, type VaultProvider } from "@/api/vault";
import { useJobsStore } from "@/stores/jobs";
import { useLayoutStore } from "@/stores/layout";
import { textValue } from "@/utils/provider-fields";
import { useVaultStore } from "@/stores/vault";

const { t, te, locale } = useI18n();
const route = useRoute();
const layoutStore = useLayoutStore();
const vaultStore = useVaultStore();
const jobsStore = useJobsStore();
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;

// Callback OAuth redireciona pra cá com ?connected=1.
const connected = computed(() => route.query.connected === "1");

const providers = computed(() => vaultStore.providers);
// Origens são só contas externas: o provedor principal é o destino
// cifrado do cofre e nunca aparece como origem.
const sources = computed(() => providers.value.filter((p) => !p.primary));
const providerId = ref("");
const currentPath = ref("");
const entries = ref<ImportEntry[]>([]);
const browsing = ref(false);
const selected = ref<Set<string>>(new Set());
const dest = ref("/Importados");
const moveMode = ref(false); // padrão: copiar (mantém na origem)
const moveConfirmed = ref(false);
const overwrite = ref(false);
const formOpen = ref(false);
const formKey = ref(0);
const disconnectingId = ref("");
const createdMove = ref(false);
const bwlimit = ref("");
const estimate = ref<ImportEstimate | null>(null);
const estimating = ref(false);
const creating = ref(false);
const created = ref(false);
const error = ref("");

const selectedProvider = computed(
  () => providers.value.find((p) => p.id === providerId.value) ?? null
);

const normalizedDest = computed(() => {
  const trimmed = textValue(dest.value).replace(/\/+$/, "");
  if (trimmed === "") return "";
  return trimmed.startsWith("/") ? trimmed : `/${trimmed}`;
});

// Cifra obrigatória: destino dentro de provedor com crypt desligado
// bloqueia a confirmação (o backend também bloqueia).
const destBlocker = computed(() =>
  normalizedDest.value
    ? destCryptBlocker(normalizedDest.value, providers.value)
    : null
);

const crumbs = computed(() => {
  const leadingSlash = currentPath.value.startsWith("/");
  const segments = currentPath.value.split("/").filter(Boolean);
  return segments.map((name, i) => ({
    name,
    path: (leadingSlash ? "/" : "") + segments.slice(0, i + 1).join("/"),
  }));
});

const allInFolderSelected = computed(
  () =>
    entries.value.length > 0 &&
    entries.value.every((e) => selected.value.has(e.path))
);

const canEstimate = computed(
  () => providerId.value !== "" && selected.value.size > 0
);
const canConfirm = computed(
  () =>
    canEstimate.value &&
    normalizedDest.value !== "" &&
    destBlocker.value === null &&
    !vaultStore.locked &&
    // Mover exige estimativa carregada + confirmação explícita do que
    // será apagado da origem.
    (!moveMode.value || (estimate.value !== null && moveConfirmed.value))
);

const providerTypeLabel = (type: string): string =>
  te(`vault.types.${type}`) ? t(`vault.types.${type}`) : type;

const providerIcon = (type: string): string =>
  (
    ({
      drive: "add_to_drive",
      onedrive: "cloud",
      dropbox: "cloud",
      icloud: "cloud",
      s3: "storage",
      sftp: "dns",
      webdav: "language",
      local: "folder",
      storagebox: "storage",
    }) as Record<string, string>
  )[type] ?? "cloud";

const formatModTime = (modTime: string): string => {
  if (!modTime) return "—";
  const date = new Date(modTime);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString(locale.value);
};

async function loadProviders() {
  error.value = "";
  try {
    await vaultStore.loadProviders();
    if (
      providerId.value &&
      !sources.value.some((p) => p.id === providerId.value)
    ) {
      providerId.value = "";
      entries.value = [];
      selected.value = new Set();
      estimate.value = null;
      moveConfirmed.value = false;
    }
  } catch (err) {
    error.value = t("import.providersFailed", {
      error: vaultErrorMessage(err),
    });
  }
}

async function browse(path: string) {
  if (!providerId.value) return;
  browsing.value = true;
  error.value = "";
  try {
    const result = await browseImport(providerId.value, path);
    currentPath.value = result.path;
    entries.value = result.entries;
  } catch (err) {
    error.value = t("import.browseFailed", {
      error: vaultErrorMessage(err),
    });
  } finally {
    browsing.value = false;
  }
}

function selectProvider(provider: VaultProvider) {
  if (provider.id === providerId.value) return;
  providerId.value = provider.id;
  currentPath.value = "";
  entries.value = [];
  selected.value = new Set();
  estimate.value = null;
  moveConfirmed.value = false;
  created.value = false;
  void browse("");
}

function openConnectForm() {
  formKey.value++;
  formOpen.value = true;
}

// Origem conectada inline: recarrega e já seleciona a nova.
async function onSourceSaved(_created: boolean, provider?: VaultProvider) {
  formOpen.value = false;
  await loadProviders();
  const fresh =
    (provider &&
      sources.value.find((p) => p.id === provider.id && p.enabled)) ||
    (provider?.enabled ? provider : null);
  if (fresh) selectProvider(fresh);
  $showSuccess(t("import.connected"));
}

// OAuth abriu em outra aba: vigia a lista por ~2 min e seleciona a origem
// nova quando o callback criar o provedor (o retorno ?connected=1 na aba
// do OAuth também seleciona — ver onMounted).
let oauthPoll: number | null = null;
function stopOAuthPoll() {
  if (oauthPoll !== null) {
    window.clearInterval(oauthPoll);
    oauthPoll = null;
  }
}
function onOAuthStarted() {
  stopOAuthPoll();
  const known = new Set(sources.value.map((p) => p.id));
  let attempts = 0;
  oauthPoll = window.setInterval(async () => {
    attempts++;
    if (attempts > 40) {
      stopOAuthPoll();
      return;
    }
    await loadProviders();
    const fresh = sources.value.find((p) => !known.has(p.id) && p.enabled);
    if (fresh) {
      stopOAuthPoll();
      formOpen.value = false;
      selectProvider(fresh);
      $showSuccess(t("import.connected"));
    }
  }, 3000);
}

async function disconnect(provider: VaultProvider) {
  if (!window.confirm(t("import.disconnectConfirm", { name: provider.name }))) {
    return;
  }
  disconnectingId.value = provider.id;
  error.value = "";
  try {
    await vaultStore.removeProvider(provider.id);
    if (providerId.value === provider.id) {
      providerId.value = "";
      currentPath.value = "";
      entries.value = [];
      selected.value = new Set();
      estimate.value = null;
      moveConfirmed.value = false;
    }
    $showSuccess(t("import.disconnected"));
  } catch (err) {
    error.value = t("import.disconnectFailed", {
      error: vaultErrorMessage(err),
    });
  } finally {
    disconnectingId.value = "";
  }
}

function toggleEntry(path: string) {
  const next = new Set(selected.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  selected.value = next;
}

function toggleAllInFolder() {
  const next = new Set(selected.value);
  if (allInFolderSelected.value) {
    for (const entry of entries.value) next.delete(entry.path);
  } else {
    for (const entry of entries.value) next.add(entry.path);
  }
  selected.value = next;
}

function clearSelection() {
  selected.value = new Set();
}

let estimateTimer: number | null = null;
function scheduleAutoEstimate() {
  if (estimateTimer !== null) window.clearTimeout(estimateTimer);
  if (!moveMode.value || !canEstimate.value) return;
  estimateTimer = window.setTimeout(() => void runEstimate(), 600);
}

watch(selected, () => {
  estimate.value = null;
  moveConfirmed.value = false;
  created.value = false;
  scheduleAutoEstimate();
});

// Trocar copiar/mover reseta a confirmação; ao escolher mover, estima
// automaticamente pra mostrar quantos arquivos/GB serão apagados.
watch(moveMode, () => {
  moveConfirmed.value = false;
  scheduleAutoEstimate();
});

let estimateSeq = 0;
async function runEstimate() {
  if (!canEstimate.value) return;
  const seq = ++estimateSeq;
  const forProvider = providerId.value;
  const paths = [...selected.value];
  estimating.value = true;
  error.value = "";
  try {
    const result = await estimateImport(forProvider, paths);
    // Seleção/origem mudou no meio: resultado velho não vale (a
    // confirmação de mover tem que ser sobre a seleção atual).
    if (
      seq === estimateSeq &&
      forProvider === providerId.value &&
      paths.length === selected.value.size &&
      paths.every((path) => selected.value.has(path))
    ) {
      estimate.value = result;
    }
  } catch (err) {
    if (seq === estimateSeq) {
      error.value = t("import.estimateFailed", {
        error: vaultErrorMessage(err),
      });
    }
  } finally {
    if (seq === estimateSeq) estimating.value = false;
  }
}

async function confirmImport() {
  if (!canConfirm.value) return;
  creating.value = true;
  error.value = "";
  try {
    const move = moveMode.value;
    await vaultStore.withKey(() =>
      createImport({
        providerId: providerId.value,
        paths: [...selected.value],
        dest: normalizedDest.value,
        move,
        overwrite: overwrite.value,
        bwlimit: textValue(bwlimit.value),
      })
    );
    created.value = true;
    createdMove.value = move;
    selected.value = new Set();
    estimate.value = null;
    moveConfirmed.value = false;
    moveMode.value = false; // volta pro padrão seguro: copiar
    $showSuccess(t(move ? "import.createdMove" : "import.created"));
    // Mostra o job no painel de tarefas na hora.
    jobsStore.start();
    await jobsStore.refresh();
  } catch (err) {
    error.value = t("import.createFailed", {
      error: vaultErrorMessage(err),
    });
  } finally {
    creating.value = false;
  }
}

async function onUnlocked() {
  await loadProviders();
}

onMounted(async () => {
  vaultStore.start();
  jobsStore.start();
  await vaultStore.refresh();
  await loadProviders();
  if (connected.value && !providerId.value) {
    // Retorno do OAuth: seleciona a origem recém-conectada (pelo nome
    // guardado ao iniciar; senão a última temporária/última da lista).
    let pendingName = "";
    try {
      pendingName = sessionStorage.getItem("import-pending-source") ?? "";
      sessionStorage.removeItem("import-pending-source");
    } catch {
      /* sem storage */
    }
    const enabledSources = sources.value.filter((p) => p.enabled);
    const fresh =
      enabledSources.find((p) => p.name === pendingName) ??
      [...enabledSources].reverse().find((p) => p.temporary) ??
      enabledSources[enabledSources.length - 1];
    if (fresh) selectProvider(fresh);
  }
});

onUnmounted(() => {
  stopOAuthPoll();
  if (estimateTimer !== null) window.clearTimeout(estimateTimer);
});
</script>

<style scoped>
.import-column {
  width: 100% !important;
}
.import-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.import-title h2 {
  display: flex;
  align-items: center;
  gap: 0.4em;
}
.import-title h2 i {
  color: #ff7a1a;
}
.import-direction {
  display: flex;
  align-items: center;
  gap: 0.4em;
  color: #ff7a1a;
  font-size: 1.05em;
}
.import-encrypted-hint {
  display: flex;
  align-items: center;
  gap: 0.4em;
  color: var(--textSecondary);
}
.import-encrypted-hint i {
  color: #ff7a1a;
  font-size: 1.2em;
}
.import-step {
  margin: 1.4em 0 0.6em;
  padding-top: 1em;
  border-top: 1px solid var(--divider);
}
.import-providers {
  display: flex;
  flex-direction: column;
  gap: 0.5em;
}
.import-provider {
  display: flex;
  align-items: center;
  gap: 0.5em;
  width: 100%;
  padding: 0.85em 1em;
  border: 1px solid var(--borderPrimary);
  border-radius: 10px;
  background: var(--surfaceSecondary);
  color: var(--textSecondary);
  box-sizing: border-box;
}
.import-provider__select {
  display: flex;
  align-items: center;
  gap: 0.75em;
  flex: 1 1 auto;
  min-width: 0;
  padding: 0;
  border: none;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.import-provider__select > i {
  color: #ff7a1a;
  font-size: 1.8em;
}
.import-disconnect {
  flex: 0 0 auto;
  min-height: 2.25em;
  padding: 0.2em 0.6em;
}
.import-disconnect i {
  vertical-align: middle;
  font-size: 1.15em;
}
.import-provider--selected {
  border-color: #ff7a1a;
  outline: 1px solid #ff7a1a;
}
.import-provider--disabled {
  opacity: 0.5;
}
.import-provider__select[disabled] {
  cursor: not-allowed;
}
.import-mode {
  border: 1px solid var(--borderPrimary);
  border-radius: 10px;
  margin: 1em 0;
  padding: 0.85em 1em;
  display: flex;
  flex-direction: column;
  gap: 0.75em;
}
.import-mode legend {
  padding: 0 0.4em;
  font-weight: 600;
  color: var(--textSecondary);
}
.import-mode__option {
  display: flex;
  align-items: flex-start;
  gap: 0.5em;
  cursor: pointer;
}
.import-mode__option input {
  margin-top: 0.25em;
}
.import-move-confirm {
  display: flex;
  align-items: flex-start;
  gap: 0.5em;
  cursor: pointer;
  font-weight: 600;
}
.import-move-confirm input {
  margin-top: 0.25em;
}
.import-provider__main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5em;
}
.import-provider__sub {
  flex-basis: 100%;
  color: var(--textPrimary);
  font-size: 0.9em;
}
.import-provider__check {
  margin-left: auto;
  color: #2e9e5b !important;
  font-size: 1.4em !important;
}
.import-badge {
  padding: 0.1em 0.6em;
  border-radius: 999px;
  background: #ff7a1a;
  color: #fff;
  font-size: 0.75em;
  font-weight: 600;
}
.import-inline-icon {
  vertical-align: middle;
  font-size: 1.2em;
}
.import-locked {
  padding: 0.85em 1em;
  border: 1px solid var(--red);
  border-radius: 10px;
  margin: 1em 0;
}
.import-breadcrumb {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.3em;
  margin-bottom: 0.5em;
}
.import-crumb {
  background: none;
  border: none;
  padding: 0.2em 0.3em;
  color: #ff7a1a;
  font: inherit;
  cursor: pointer;
}
.import-crumb[disabled] {
  color: var(--textSecondary);
  cursor: default;
  font-weight: 600;
}
.import-crumb-sep {
  color: var(--textPrimary);
}
.import-selected-count {
  margin-left: auto;
  color: var(--textSecondary);
  font-weight: 600;
}
.import-clear {
  min-height: 2em;
  padding: 0.2em 0.6em;
}
.import-table-wrap {
  overflow-x: auto;
}
.import-table {
  width: 100%;
  border-collapse: collapse;
}
.import-table th,
.import-table td {
  text-align: left;
  padding: 0.5em;
  white-space: nowrap;
}
.import-name i {
  vertical-align: middle;
  color: #ff7a1a;
}
.import-dir {
  background: none;
  border: none;
  padding: 0;
  color: inherit;
  font: inherit;
  cursor: pointer;
}
.import-dir:hover {
  text-decoration: underline;
}
.import-hint {
  display: block;
  margin-top: 0.25em;
  color: var(--textPrimary);
  line-height: 1.4;
}
.import-radios {
  display: flex;
  flex-wrap: wrap;
  gap: 1.5em;
}
.import-radios label {
  display: flex;
  align-items: center;
  gap: 0.5em;
  cursor: pointer;
}
.import-warning {
  padding: 0.85em 1em;
  border: 1px solid var(--red);
  border-radius: 10px;
  color: var(--textSecondary);
  line-height: 1.5;
}
.import-error {
  color: var(--red);
}
.import-ok {
  color: #2e9e5b;
}
.import-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5em;
  margin-top: 1em;
}
.import-actions .button {
  min-height: 2.5em;
}
.import-confirm {
  background: #ff7a1a;
}
@media (max-width: 640px) {
  .import-actions .button {
    flex: 1 1 auto;
    min-height: 2.75em;
  }
  .import-selected-count {
    margin-left: 0;
    flex-basis: 100%;
  }
}
</style>
