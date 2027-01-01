<template>
  <div v-if="vaultStore.enabled" class="vault-sidebar">
    <div class="vault-sidebar__status">
      <i
        class="material-icons"
        :class="{ 'vault-sidebar__icon--locked': locked }"
      >
        {{ locked ? "lock" : "lock_open" }}
      </i>
      <span>
        {{ locked ? t("vault.locked") : t("vault.unlocked") }}
        <small v-if="!locked && minutes !== null" class="vault-sidebar__sub">
          {{
            minutes === 0
              ? t("vault.autoLockSoon")
              : t("vault.autoLockIn", { count: minutes })
          }}
        </small>
        <small
          v-else-if="!locked && !vaultStore.mounted"
          class="vault-sidebar__sub vault-sidebar__sub--warn"
        >
          {{ t("vault.notMounted") }}
        </small>
      </span>
    </div>
    <button
      v-if="isAdmin && !locked"
      class="action vault-sidebar__action"
      :disabled="vaultStore.busy !== null"
      @click="lock"
    >
      <i class="material-icons">lock</i>
      <span>{{
        vaultStore.busy === "lock" ? t("vault.locking") : t("vault.lockNow")
      }}</span>
    </button>
    <button
      v-else-if="isAdmin && locked"
      class="action vault-sidebar__action"
      @click="goUnlock"
    >
      <i class="material-icons">lock_open</i>
      <span>{{ t("vault.unlock") }}</span>
    </button>
    <p v-if="error" class="vault-sidebar__error" role="alert">{{ error }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRouter } from "vue-router";
import { vaultErrorMessage } from "@/api/vault";
import { useAuthStore } from "@/stores/auth";
import { useLayoutStore } from "@/stores/layout";
import { useVaultStore } from "@/stores/vault";
import { lockVaultWithConfirm } from "@/utils/vault";

const { t } = useI18n();
const router = useRouter();
const authStore = useAuthStore();
const layoutStore = useLayoutStore();
const vaultStore = useVaultStore();

const error = ref("");
const isAdmin = computed(() => authStore.user?.perm.admin === true);
const locked = computed(() => vaultStore.locked);
const minutes = computed(() => vaultStore.minutesUntilAutoLock);

const lock = async () => {
  error.value = "";
  try {
    await lockVaultWithConfirm(t("vault.lockActiveConfirm"));
  } catch (err) {
    error.value = t("vault.lockFailed", { error: vaultErrorMessage(err) });
  }
};

const goUnlock = () => {
  layoutStore.closeHovers();
  void router.push({ path: "/files/" });
};
</script>

<style scoped>
.vault-sidebar {
  margin: 0.75em 0.5em;
  padding: 0.75em;
  border: 1px solid var(--borderPrimary);
  border-radius: 10px;
  background: var(--surfaceSecondary);
}

.vault-sidebar__status {
  display: flex;
  align-items: center;
  gap: 0.5em;
  padding: 0 0.25em 0.5em;
  color: var(--textSecondary);
  font-weight: 500;
}

.vault-sidebar__status .material-icons {
  color: #ff7a1a;
}

.vault-sidebar__icon--locked {
  color: var(--red) !important;
}

.vault-sidebar__sub {
  display: block;
  font-weight: 400;
  font-size: 0.8em;
  color: var(--textPrimary);
}

.vault-sidebar__sub--warn {
  color: var(--red);
}

.vault-sidebar__error {
  margin: 0.5em 0.25em 0;
  color: var(--red);
  font-size: 0.85em;
}
</style>
