<template>
  <div v-if="vaultStore.passwordPromptOpen" class="vault-password-prompt">
    <form class="card floating" @submit.prevent="submit">
      <div class="card-title">
        <h2>{{ t("vault.keyRequiredTitle") }}</h2>
      </div>
      <div class="card-content">
        <p>{{ t("vault.keyRequiredBody") }}</p>
        <label for="vault-key-password">{{ t("vault.password") }}</label>
        <input
          id="vault-key-password"
          ref="input"
          v-model="password"
          class="input input--block"
          type="password"
          autocomplete="current-password"
        />
      </div>
      <div class="card-action">
        <button
          type="button"
          class="button button--flat button--grey"
          @click="cancel"
        >
          {{ t("buttons.cancel") }}
        </button>
        <button
          type="submit"
          class="button button--flat"
          :disabled="password.length === 0"
        >
          <i class="material-icons">lock_open</i>
          {{ t("vault.unlock") }}
        </button>
      </div>
    </form>
  </div>
</template>

<script setup lang="ts">
import { nextTick, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useVaultStore } from "@/stores/vault";

// Modal aberto pela store quando uma ação recebe 428 (montagem adotada
// após restart, sem a chave em memória). A senha só vai pro unlock
// (rate-limit do servidor) e a ação original é repetida pela store.
const { t } = useI18n();
const vaultStore = useVaultStore();
const password = ref("");
const input = ref<HTMLInputElement | null>(null);

watch(
  () => vaultStore.passwordPromptOpen,
  async (open) => {
    password.value = "";
    if (open) {
      await nextTick();
      input.value?.focus();
    }
  }
);

const submit = () => {
  if (password.value.length === 0) return;
  const value = password.value;
  password.value = "";
  vaultStore.answerVaultPassword(value);
};

const cancel = () => {
  password.value = "";
  vaultStore.answerVaultPassword(null);
};
</script>

<style scoped>
.vault-password-prompt {
  position: fixed;
  inset: 0;
  z-index: 1200;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0, 0, 0, 0.55);
  padding: 1em;
}
.vault-password-prompt .card {
  width: 100%;
  max-width: 26em;
}
</style>
