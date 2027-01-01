<template>
  <div class="row">
    <div class="column vault-column">
      <div class="card">
        <div class="card-title">
          <h2>{{ t("vault.statusTitle") }}</h2>
        </div>
        <div class="card-content">
          <p v-if="!status" class="small">{{ t("files.loading") }}</p>
          <template v-else>
            <p v-if="!status.enabled" class="small">
              {{ t("vault.disabledBody") }}
            </p>
            <div v-else class="vault-status">
              <i
                class="material-icons vault-status__icon"
                :class="{ 'vault-status__icon--locked': vaultStore.locked }"
              >
                {{ vaultStore.locked ? "lock" : "lock_open" }}
              </i>
              <div>
                <strong>
                  {{
                    vaultStore.locked ? t("vault.locked") : t("vault.unlocked")
                  }}
                </strong>
                <span class="vault-status__sub">
                  {{
                    status.mounted ? t("vault.mounted") : t("vault.notMounted")
                  }}
                  <template v-if="status.unlockedSince">
                    ·
                    {{
                      t("vault.unlockedSince", {
                        date: formatDate(status.unlockedSince),
                      })
                    }}
                  </template>
                  <template v-if="minutes !== null">
                    ·
                    {{
                      minutes === 0
                        ? t("vault.autoLockSoon")
                        : t("vault.autoLockIn", { count: minutes })
                    }}
                  </template>
                </span>
              </div>
            </div>

            <vault-unlock-form
              v-if="status.enabled && vaultStore.locked"
              class="vault-unlock-inline"
            />

            <p>
              <label for="vault-auto-lock">{{ t("vault.autoLock") }}</label>
              <select
                id="vault-auto-lock"
                class="input input--block"
                :value="status.autoLockMinutes"
                :disabled="vaultStore.busy !== null"
                @change="changeAutoLock"
              >
                <option
                  v-for="option in autoLockOptions"
                  :key="option"
                  :value="option"
                >
                  {{ autoLockLabel(option) }}
                </option>
              </select>
              <small v-if="status.autoLockMinutes === 0" class="vault-warning">
                {{ t("vault.autoLockNeverWarning") }}
              </small>
            </p>

            <div v-if="status.enabled" class="vault-actions">
              <button
                v-if="!vaultStore.locked"
                class="button"
                type="button"
                :disabled="vaultStore.busy !== null"
                @click="lock"
              >
                {{
                  vaultStore.busy === "lock"
                    ? t("vault.locking")
                    : t("vault.lockNow")
                }}
              </button>
              <button
                class="button"
                type="button"
                :disabled="vaultStore.busy !== null || vaultStore.locked"
                @click="remount"
              >
                {{
                  vaultStore.busy === "remount"
                    ? t("vault.remounting")
                    : t("vault.remount")
                }}
              </button>
            </div>

            <div v-if="status.events.length > 0" class="vault-events">
              <h3>{{ t("vault.events") }}</h3>
              <ul>
                <li v-for="(event, i) in recentEvents" :key="i">
                  <span class="vault-events__at">{{
                    formatDate(event.at)
                  }}</span>
                  {{ event.msg }}
                </li>
              </ul>
            </div>
          </template>
        </div>
      </div>

      <div class="card">
        <div class="card-title">
          <h2>{{ t("vault.providersTitle") }}</h2>
        </div>
        <div class="card-content">
          <p class="small">{{ t("vault.providersBody") }}</p>
          <p v-if="connected" class="vault-ok" role="status">
            {{ t("import.connected") }}
          </p>

          <p v-if="vaultStore.loadingProviders" class="small">
            {{ t("files.loading") }}
          </p>
          <p v-else-if="providers.length === 0" class="small">
            {{ t("vault.noProviders") }}
          </p>

          <div v-else class="vault-providers">
            <article
              v-for="provider in providers"
              :key="provider.id"
              class="vault-provider"
            >
              <div class="vault-provider__main">
                <strong>{{ provider.name }}</strong>
                <span v-if="provider.primary" class="vault-badge">
                  {{ t("vault.primary") }}
                </span>
                <span
                  v-if="!provider.enabled"
                  class="vault-badge vault-badge--muted"
                >
                  {{ t("vault.enabledLabel") }}: {{ t("vault.no") }}
                </span>
                <span class="vault-provider__sub">
                  {{ t(`vault.types.${provider.type}`) }} ·
                  {{ t("vault.folder") }}: {{ provider.path || "/" }} ·
                  {{ t("vault.encrypted") }}:
                  {{ provider.crypt ? t("vault.yes") : t("vault.no") }} ·
                  {{
                    provider.mounted
                      ? t("vault.mounted")
                      : t("vault.notMounted")
                  }}
                </span>
              </div>
              <div class="vault-provider__actions">
                <button
                  class="button button--flat"
                  type="button"
                  :disabled="testingId === provider.id"
                  @click="testExisting(provider)"
                >
                  {{
                    testingId === provider.id
                      ? t("vault.testing")
                      : t("vault.test")
                  }}
                </button>
                <button
                  class="button button--flat"
                  type="button"
                  @click="startEdit(provider)"
                >
                  {{ t("buttons.update") }}
                </button>
                <button
                  class="button button--flat button--red"
                  type="button"
                  :disabled="provider.primary"
                  :title="provider.primary ? t('vault.primaryHint') : ''"
                  @click="remove(provider)"
                >
                  {{ t("vault.remove") }}
                </button>
              </div>
              <p
                v-if="testResults[provider.id]"
                :class="
                  testResults[provider.id].ok ? 'vault-ok' : 'vault-warning'
                "
                role="status"
              >
                {{ testResults[provider.id].message }}
              </p>
            </article>
          </div>

          <p class="small vault-primary-hint">{{ t("vault.primaryHint") }}</p>

          <button
            v-if="!formOpen"
            class="button"
            type="button"
            @click="startCreate"
          >
            <i class="material-icons vault-add-icon">add</i>
            {{ t("vault.addProvider") }}
          </button>

          <provider-form
            v-if="formOpen"
            :key="formKey"
            :provider="editing"
            @saved="onSaved"
            @cancel="formOpen = false"
          />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, onMounted, reactive, ref } from "vue";
import { useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { vaultErrorMessage, type VaultProvider } from "@/api/vault";
import ProviderForm from "@/components/settings/ProviderForm.vue";
import VaultUnlockForm from "@/components/VaultUnlockForm.vue";
import { useVaultStore } from "@/stores/vault";
import { lockVaultWithConfirm } from "@/utils/vault";

const { t, locale } = useI18n();
const route = useRoute();
const vaultStore = useVaultStore();
// Callback OAuth redireciona pra cá com ?connected=1.
const connected = computed(() => route.query.connected === "1");
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;
const $showError = inject<IToastError>("$showError")!;

const status = computed(() => vaultStore.status);
const providers = computed(() => vaultStore.providers);
const minutes = computed(() => vaultStore.minutesUntilAutoLock);
const recentEvents = computed(() =>
  [...(status.value?.events ?? [])].slice(-10).reverse()
);

// Inclui o valor atual se ele não estiver na lista padrão (ex.: veio do
// servidor com outro número), pra o select não ficar em branco.
const autoLockOptions = computed(() => {
  const options = [15, 30, 60, 120, 240, 480, 0];
  const current = status.value?.autoLockMinutes;
  if (current !== undefined && !options.includes(current)) {
    options.splice(options.length - 1, 0, current);
  }
  return options;
});
const autoLockLabel = (minutesOption: number): string => {
  if (minutesOption === 0) return t("vault.autoLockNever");
  if (minutesOption < 60 || minutesOption % 60 !== 0) {
    return t("vault.autoLockMinutes", { count: minutesOption });
  }
  return t("vault.autoLockHours", { count: minutesOption / 60 });
};

const formatDate = (unixSeconds: number): string =>
  new Date(unixSeconds * 1000).toLocaleString(locale.value);

onMounted(async () => {
  vaultStore.start();
  await vaultStore.refresh();
  try {
    await vaultStore.loadProviders();
  } catch (err) {
    $showError(err instanceof Error ? err : new Error(String(err)));
  }
});

const changeAutoLock = async (event: Event) => {
  const value = Number((event.target as HTMLSelectElement).value);
  try {
    await vaultStore.setAutoLockMinutes(value);
    $showSuccess(t("vault.settingsSaved"));
  } catch (err) {
    $showError(
      new Error(t("vault.settingsFailed", { error: vaultErrorMessage(err) }))
    );
    await vaultStore.refresh(); // volta o select pro valor real
  }
};

const lock = async () => {
  try {
    await lockVaultWithConfirm(t("vault.lockActiveConfirm"));
  } catch (err) {
    $showError(
      new Error(t("vault.lockFailed", { error: vaultErrorMessage(err) }))
    );
  }
};

const remount = async () => {
  try {
    await vaultStore.remount();
    $showSuccess(t("vault.remountDone"));
    await vaultStore.loadProviders().catch(() => undefined);
  } catch (err) {
    $showError(
      new Error(t("vault.remountFailed", { error: vaultErrorMessage(err) }))
    );
  }
};

// --- Provedores ---
const formOpen = ref(false);
const editing = ref<VaultProvider | null>(null);
const formKey = ref(0);
const testingId = ref<string | null>(null);
const testResults = reactive<Record<string, { ok: boolean; message: string }>>(
  {}
);

const startCreate = () => {
  editing.value = null;
  formKey.value++;
  formOpen.value = true;
};

const startEdit = (provider: VaultProvider) => {
  editing.value = provider;
  formKey.value++;
  formOpen.value = true;
};

const onSaved = async (created: boolean) => {
  formOpen.value = false;
  editing.value = null;
  $showSuccess(t(created ? "vault.providerCreated" : "vault.providerSaved"));
  await vaultStore.loadProviders().catch(() => undefined);
  await vaultStore.refresh();
};

const testExisting = async (provider: VaultProvider) => {
  testingId.value = provider.id;
  try {
    const result = await vaultStore.testProvider({ id: provider.id });
    testResults[provider.id] = result.ok
      ? { ok: true, message: t("vault.testOk") }
      : {
          ok: false,
          message: t("vault.testFailed", { error: result.error ?? "" }),
        };
  } catch (err) {
    testResults[provider.id] = {
      ok: false,
      message: t("vault.testFailed", { error: vaultErrorMessage(err) }),
    };
  } finally {
    testingId.value = null;
  }
};

const remove = async (provider: VaultProvider) => {
  if (provider.primary) return;
  if (!window.confirm(t("vault.removeConfirm", { name: provider.name }))) {
    return;
  }
  try {
    await vaultStore.removeProvider(provider.id);
    $showSuccess(t("vault.removed"));
  } catch (err) {
    $showError(
      new Error(t("vault.removeFailed", { error: vaultErrorMessage(err) }))
    );
  }
};
</script>

<style scoped>
.vault-column {
  width: 100% !important;
}

.vault-status {
  display: flex;
  align-items: center;
  gap: 0.75em;
  margin-bottom: 1em;
}

.vault-status__icon {
  font-size: 2.2em;
  color: #ff7a1a;
}

.vault-status__icon--locked {
  color: var(--red);
}

.vault-status__sub {
  display: block;
  color: var(--textPrimary);
  font-size: 0.9em;
}

.vault-unlock-inline {
  margin-bottom: 1em;
}

.vault-warning {
  display: block;
  margin-top: 0.25em;
  color: var(--red);
  line-height: 1.4;
}

.vault-ok {
  color: #2e9e5b;
}

.vault-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5em;
}

.vault-actions .button {
  min-height: 2.5em;
}

.vault-events {
  margin-top: 1.25em;
}

.vault-events ul {
  margin: 0;
  padding-left: 1.2em;
  color: var(--textPrimary);
  font-size: 0.9em;
  line-height: 1.6;
}

.vault-events__at {
  color: var(--textSecondary);
  font-weight: 500;
}

.vault-providers {
  display: flex;
  flex-direction: column;
  gap: 0.75em;
  margin: 1em 0;
}

.vault-provider {
  padding: 0.85em 1em;
  border: 1px solid var(--borderPrimary);
  border-radius: 10px;
  background: var(--surfaceSecondary);
}

.vault-provider__main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5em;
}

.vault-provider__sub {
  flex-basis: 100%;
  color: var(--textPrimary);
  font-size: 0.9em;
  overflow-wrap: anywhere;
}

.vault-badge {
  padding: 0.1em 0.6em;
  border-radius: 999px;
  background: #ff7a1a;
  color: #fff;
  font-size: 0.75em;
  font-weight: 600;
}

.vault-badge--muted {
  background: var(--divider);
  color: var(--textPrimary);
}

.vault-provider__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25em;
  margin-top: 0.5em;
}

.vault-provider__actions .button[disabled] {
  opacity: 0.4;
  cursor: not-allowed;
}

.vault-add-icon {
  vertical-align: middle;
  font-size: 1.2em;
}

@media (max-width: 640px) {
  .vault-provider__actions .button {
    flex: 1 1 auto;
    min-height: 2.75em;
  }

  .vault-actions .button {
    flex: 1 1 auto;
  }
}
</style>
