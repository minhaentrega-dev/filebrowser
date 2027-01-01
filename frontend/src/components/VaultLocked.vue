<template>
  <div class="vault-locked">
    <i class="material-icons vault-locked__icon">lock</i>
    <h2>{{ t("vault.lockedTitle") }}</h2>
    <p class="vault-locked__body">{{ t("vault.lockedBody") }}</p>
    <vault-unlock-form v-if="isAdmin" />
    <p v-else class="vault-locked__ask">{{ t("vault.lockedAskAdmin") }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import { useAuthStore } from "@/stores/auth";
import VaultUnlockForm from "@/components/VaultUnlockForm.vue";

const { t } = useI18n();
const authStore = useAuthStore();
const isAdmin = computed(() => authStore.user?.perm.admin === true);
</script>

<style scoped>
.vault-locked {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 3em 1em;
  color: var(--textSecondary);
}

.vault-locked__icon {
  font-size: 4em;
  color: #ff7a1a;
}

.vault-locked h2 {
  margin: 0.4em 0 0.25em;
}

.vault-locked__body {
  max-width: 28em;
  margin: 0 0 1.5em;
  color: var(--textPrimary);
  line-height: 1.5;
}

.vault-locked__ask {
  color: var(--textPrimary);
}
</style>
