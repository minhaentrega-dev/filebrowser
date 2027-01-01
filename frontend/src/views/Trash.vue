<template>
  <errors v-if="error" :errorCode="error.status" />
  <div class="row" v-else-if="!layoutStore.loading">
    <div class="column">
      <div class="card">
        <div class="card-title trash-title">
          <h2>
            <i class="material-icons">delete</i> {{ t("trash.title") }}
          </h2>
          <button
            v-if="items.length > 0"
            class="button button--flat button--red"
            @click="askEmpty"
          >
            {{ t("trash.empty") }}
          </button>
        </div>

        <div class="card-content">
          <p class="small">
            {{
              t("trash.description", {
                days: retentionDays,
                size: prettyBytes(totalSize, { binary: true }),
              })
            }}
          </p>

          <div v-if="items.length > 0" class="trash-table-wrap">
            <table class="trash-table">
              <tr>
                <th>
                  <input
                    type="checkbox"
                    :checked="allSelected"
                    @change="toggleAll"
                    :aria-label="t('trash.selectAll')"
                  />
                </th>
                <th>{{ t("trash.name") }}</th>
                <th>{{ t("trash.originalPath") }}</th>
                <th>{{ t("trash.size") }}</th>
                <th>{{ t("trash.deletedAt") }}</th>
                <th>{{ t("trash.daysRemaining") }}</th>
                <th></th>
              </tr>
              <tr v-for="item in items" :key="item.id">
                <td>
                  <input type="checkbox" v-model="selected" :value="item.id" />
                </td>
                <td class="trash-name">
                  <i class="material-icons">{{
                    item.isDir ? "folder" : "insert_drive_file"
                  }}</i>
                  {{ item.name }}
                </td>
                <td class="trash-path">{{ item.originalPath }}</td>
                <td>{{ prettyBytes(item.size, { binary: true }) }}</td>
                <td>{{ formatDate(item.deletedAt) }}</td>
                <td>{{ item.daysRemaining }}</td>
                <td class="trash-actions">
                  <button
                    class="action"
                    @click="restore(item)"
                    :aria-label="t('trash.restore')"
                    :title="t('trash.restore')"
                  >
                    <i class="material-icons">restore_from_trash</i>
                  </button>
                  <button
                    class="action"
                    @click="askDelete([item])"
                    :aria-label="t('trash.deleteForever')"
                    :title="t('trash.deleteForever')"
                  >
                    <i class="material-icons">delete_forever</i>
                  </button>
                </td>
              </tr>
            </table>
          </div>
          <h2 class="message" v-else>
            <i class="material-icons">delete_outline</i>
            <span>{{ t("trash.emptyMessage") }}</span>
          </h2>

          <p v-if="selected.length > 0">
            <button class="button button--flat" @click="restoreSelected">
              {{ t("trash.restoreSelected", { count: selected.length }) }}
            </button>
            <button
              class="button button--flat button--red"
              @click="askDeleteSelected"
            >
              {{ t("trash.deleteSelected", { count: selected.length }) }}
            </button>
          </p>
        </div>
      </div>
    </div>

    <div v-if="confirm" class="trash-confirm-overlay" @click.self="confirm = null">
      <div class="card floating trash-confirm">
        <div class="card-content">
          <p>{{ confirm.message }}</p>
        </div>
        <div class="card-action">
          <button class="button button--flat button--grey" @click="confirm = null">
            {{ t("buttons.cancel") }}
          </button>
          <button class="button button--flat button--red" @click="runConfirm">
            {{ confirm.actionLabel }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import prettyBytes from "pretty-bytes";
import Errors from "@/views/Errors.vue";
import { useLayoutStore } from "@/stores/layout";
import {
  listTrash,
  restoreTrashItem,
  deleteTrashItems,
  emptyTrash,
  type TrashItem,
} from "@/api/trash";
import { StatusError } from "@/api/utils";

const { t, locale } = useI18n();
const layoutStore = useLayoutStore();
const $showError = inject<IToastError>("$showError")!;
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;

const items = ref<TrashItem[]>([]);
const retentionDays = ref(30);
const totalSize = ref(0);
const selected = ref<string[]>([]);
const error = ref<StatusError | null>(null);
const confirm = ref<{
  message: string;
  actionLabel: string;
  run: () => Promise<void>;
} | null>(null);
let timer: ReturnType<typeof setInterval> | undefined;

const allSelected = computed(
  () => items.value.length > 0 && selected.value.length === items.value.length
);

function toggleAll() {
  selected.value = allSelected.value ? [] : items.value.map((i) => i.id);
}

function formatDate(unix: number) {
  return new Date(unix * 1000).toLocaleString(locale.value);
}

async function load() {
  try {
    const data = await listTrash();
    items.value = data.items;
    retentionDays.value = data.retentionDays;
    totalSize.value = data.totalSize;
    selected.value = selected.value.filter((id) =>
      data.items.some((i) => i.id === id)
    );
  } catch (e) {
    if (e instanceof StatusError && e.status === 403) {
      error.value = e;
    } else {
      $showError(e as Error);
    }
  }
}

async function restore(item: TrashItem) {
  try {
    await restoreTrashItem(item.id);
    $showSuccess(t("trash.restored", { name: item.name }));
  } catch (e) {
    if (e instanceof StatusError && e.status === 409) {
      confirm.value = {
        message: t("trash.restoreConflict", { name: item.name }),
        actionLabel: t("trash.restoreRenamed"),
        run: async () => {
          await restoreTrashItem(item.id, true);
          $showSuccess(t("trash.restored", { name: item.name }));
        },
      };
      return;
    }
    $showError(e as Error);
  } finally {
    await load();
  }
}

async function restoreSelected() {
  for (const item of items.value.filter((i) => selected.value.includes(i.id))) {
    await restore(item);
  }
  selected.value = [];
  await load();
}

function askDelete(list: TrashItem[]) {
  confirm.value = {
    message: t("trash.deleteForeverConfirm", { count: list.length }),
    actionLabel: t("trash.deleteForever"),
    run: async () => {
      await deleteTrashItems(list.map((i) => i.id));
      $showSuccess(t("trash.deletingInBackground"));
    },
  };
}

function askDeleteSelected() {
  askDelete(items.value.filter((i) => selected.value.includes(i.id)));
}

function askEmpty() {
  confirm.value = {
    message: t("trash.emptyConfirm", { count: items.value.length }),
    actionLabel: t("trash.empty"),
    run: async () => {
      await emptyTrash();
      $showSuccess(t("trash.deletingInBackground"));
    },
  };
}

async function runConfirm() {
  const c = confirm.value;
  confirm.value = null;
  if (!c) return;
  try {
    await c.run();
  } catch (e) {
    $showError(e as Error);
  }
  selected.value = [];
  // Exclusão definitiva roda em segundo plano: recarrega algumas vezes.
  await load();
  setTimeout(load, 1500);
  setTimeout(load, 4000);
}

onMounted(() => {
  load();
  timer = setInterval(() => {
    if (!document.hidden) load();
  }, 15000);
});
onUnmounted(() => clearInterval(timer));
</script>

<style scoped>
.trash-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.trash-title h2 {
  display: flex;
  align-items: center;
  gap: 0.4em;
}
.trash-table-wrap {
  overflow-x: auto;
}
.trash-table {
  width: 100%;
  border-collapse: collapse;
}
.trash-table th,
.trash-table td {
  text-align: left;
  padding: 0.5em;
  white-space: nowrap;
}
.trash-name i {
  vertical-align: middle;
  color: #ff7a1a;
}
.trash-path {
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.trash-actions {
  white-space: nowrap;
}
.trash-confirm-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.6);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
  padding: 1em;
}
.trash-confirm {
  max-width: 420px;
  width: 100%;
}
</style>
