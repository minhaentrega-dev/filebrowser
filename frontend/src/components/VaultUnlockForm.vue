<template>
  <form class="vault-unlock" @submit.prevent="submit">
    <label class="vault-unlock__label" for="vault-password">
      {{ t("vault.password") }}
    </label>
    <input
      id="vault-password"
      ref="input"
      v-model="password"
      class="input input--block"
      type="password"
      autocomplete="current-password"
      :disabled="busy"
    />
    <p v-if="error" class="vault-unlock__error" role="alert">{{ error }}</p>
    <button
      class="button button--block vault-unlock__button"
      type="submit"
      :disabled="busy || password.length === 0"
    >
      <i class="material-icons">lock_open</i>
      {{ busy ? t("vault.unlocking") : t("vault.unlock") }}
    </button>
  </form>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { isStatusError, vaultErrorMessage } from "@/api/vault";
import { StatusError } from "@/api/utils";
import { useVaultStore } from "@/stores/vault";

const emit = defineEmits<{ unlocked: [] }>();

const { t } = useI18n();
const vaultStore = useVaultStore();

const password = ref("");
const error = ref("");
const input = ref<HTMLInputElement | null>(null);
const busy = computed(() => vaultStore.busy === "unlock");

onMounted(() => input.value?.focus());

const submit = async () => {
  if (busy.value || password.value.length === 0) return;
  error.value = "";
  try {
    await vaultStore.unlock(password.value);
    password.value = "";
    emit("unlocked");
  } catch (err) {
    // Senha errada / rate-limit: erro claro na tela, sem recarregar.
    if (isStatusError(err, 403)) {
      error.value = t("vault.wrongPassword");
    } else if (isStatusError(err, 429)) {
      const retryAfter =
        err instanceof StatusError ? err.retryAfter : undefined;
      error.value = retryAfter
        ? t("vault.rateLimited", { seconds: retryAfter })
        : t("vault.rateLimitedNoTime");
    } else {
      error.value = t("vault.unlockFailed", {
        error: vaultErrorMessage(err),
      });
    }
    password.value = "";
    input.value?.focus();
  }
};
</script>

<style scoped>
.vault-unlock {
  width: 100%;
  max-width: 22em;
  text-align: left;
}

.vault-unlock__label {
  display: block;
  margin-bottom: 0.35em;
  font-size: 0.85em;
  font-weight: 500;
  color: var(--textPrimary);
}

.vault-unlock__error {
  margin: 0.25em 0 0.75em;
  color: var(--red);
  font-size: 0.9em;
}

.vault-unlock__button {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.4em;
  background: #ff7a1a;
  min-height: 2.75em;
}

.vault-unlock__button .material-icons {
  font-size: 1.2em;
}
</style>
