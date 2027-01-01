<template>
  <div class="card floating">
    <div class="card-title">
      <h2>{{ t("prompts.folderExistsTitle") }}</h2>
    </div>
    <div class="card-content">
      <p>
        {{
          t("prompts.folderExistsMessage", {
            names: names.join(", "),
          })
        }}
      </p>
    </div>
    <div class="card-action">
      <button
        @click="closeHovers"
        class="button button--flat button--grey"
        tabindex="3"
      >
        {{ t("buttons.cancel") }}
      </button>
      <button
        @click="(event) => currentPrompt?.confirm(event, 'overwrite')"
        class="button button--flat"
        tabindex="2"
      >
        {{ t("prompts.folderExistsOverwrite") }}
      </button>
      <button
        id="focus-prompt"
        @click="(event) => currentPrompt?.confirm(event, 'skip')"
        class="button button--flat"
        tabindex="1"
      >
        {{ t("prompts.folderExistsSkip") }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from "vue-i18n";
import { useLayoutStore } from "@/stores/layout";

const { t } = useI18n();
const layoutStore = useLayoutStore();
const { currentPrompt, closeHovers } = layoutStore;
const names: string[] = currentPrompt?.props?.names ?? [];
</script>
