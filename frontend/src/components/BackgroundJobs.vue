<template>
  <div
    v-if="jobsStore.visibleJobs.length > 0"
    class="upload-files bg-jobs"
    v-bind:class="{ closed: !open }"
  >
    <div class="card floating">
      <div class="card-title">
        <h2>{{ $t("jobs.title") }}</h2>
        <button
          class="action"
          @click="open = !open"
          :aria-label="$t('jobs.title')"
          :title="$t('jobs.title')"
        >
          <i class="material-icons">{{
            open ? "keyboard_arrow_down" : "keyboard_arrow_up"
          }}</i>
        </button>
      </div>
      <div class="card-content file-icons">
        <div class="file" v-for="job in jobsStore.visibleJobs" :key="job.id">
          <div class="file-name">
            <i class="material-icons">{{ icon(job) }}</i>
            <span class="job-label">
              {{
                job.action === "import" && job.move
                  ? $t("jobs.importMove")
                  : $t(`jobs.${job.action}`)
              }}
              <template v-if="job.action === 'import' && job.sourceName">
                · {{ job.sourceName }}
                <template v-if="job.dest">→ {{ job.dest }}</template>
              </template>
              <template v-else>
                ·
                {{
                  $t("jobs.items", {
                    done: job.done + job.failed,
                    total: job.total,
                  })
                }}
              </template>
              · {{ percent(job) }}%
              <template v-if="job.status === 'done'">
                · {{ $t("jobs.done") }}
              </template>
              <template v-else-if="job.status === 'error'">
                · {{ $t("jobs.error") }}
              </template>
              <template v-else-if="job.status === 'cancelled'">
                · {{ $t("jobs.cancelled") }}
              </template>
            </span>
            <button
              v-if="
                job.status === 'done' ||
                job.status === 'error' ||
                job.status === 'cancelled'
              "
              class="action job-dismiss"
              @click="jobsStore.dismiss(job.id)"
              aria-label="Dismiss"
              title="Dismiss"
            >
              <i class="material-icons">close</i>
            </button>
          </div>
          <div class="file-progress">
            <div v-bind:style="{ width: percent(job) + '%' }"></div>
          </div>
          <div class="job-detail" v-if="detail(job)">{{ detail(job) }}</div>
          <div class="job-deleted" v-if="deletedItems(job).length > 0">
            {{ $t("jobs.deletedItems") }}: {{ deletedItems(job).join(", ") }}
          </div>
          <div class="job-note" v-if="job.note">{{ job.note }}</div>
          <div class="job-errors" v-if="job.failed > 0">
            {{ $t("jobs.failed", { count: job.failed }) }}:
            {{ firstError(job) }}
          </div>
          <div class="job-actions" v-if="canCancel(job) || canRetry(job)">
            <button
              v-if="canCancel(job)"
              class="button button--flat job-action"
              :disabled="busy.has(job.id)"
              @click="cancel(job)"
            >
              {{ $t("jobs.cancel") }}
            </button>
            <button
              v-if="canRetry(job)"
              class="button button--flat job-action"
              :disabled="busy.has(job.id)"
              @click="retry(job)"
            >
              <i class="material-icons">replay</i>
              {{ $t("jobs.retry") }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { inject, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import prettyBytes from "pretty-bytes";
import { useJobsStore } from "@/stores/jobs";
import { vaultErrorMessage } from "@/api/vault";
import type { BackgroundJob } from "@/api/jobs";

const { t } = useI18n();
const jobsStore = useJobsStore();
const $showError = inject<IToastError>("$showError");
const open = ref<boolean>(true);
const busy = ref<Set<string>>(new Set());

watch(
  () => jobsStore.hasActive,
  (active) => {
    if (active) open.value = true;
  }
);

const percent = (job: BackgroundJob) => {
  // Importação: progresso por bytes quando o total é conhecido.
  if (job.action === "import" && (job.bytesTotal ?? 0) > 0) {
    return Math.min(
      100,
      Math.round(((job.bytesDone ?? 0) / (job.bytesTotal ?? 1)) * 100)
    );
  }
  if (job.action === "import" && (job.filesTotal ?? 0) > 0) {
    const done = (job.filesDone ?? 0) + (job.filesSkipped ?? 0);
    return Math.min(100, Math.round((done / (job.filesTotal ?? 1)) * 100));
  }
  return job.total === 0
    ? 100
    : Math.round(((job.done + job.failed) / job.total) * 100);
};

const formatEta = (seconds: number): string => {
  if (seconds < 60) return `${Math.round(seconds)}s`;
  if (seconds < 3600) return `${Math.round(seconds / 60)}min`;
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.round((seconds % 3600) / 60);
  return minutes > 0 ? `${hours}h ${minutes}min` : `${hours}h`;
};

// Linha de detalhe da importação: bytes, velocidade, ETA, arquivos.
const detail = (job: BackgroundJob): string => {
  if (job.action !== "import") return "";
  const parts: string[] = [];
  if ((job.bytesTotal ?? 0) > 0) {
    parts.push(
      t("jobs.bytesProgress", {
        done: prettyBytes(job.bytesDone ?? 0, { binary: true }),
        total: prettyBytes(job.bytesTotal ?? 0, { binary: true }),
      })
    );
  }
  if ((job.filesTotal ?? 0) > 0) {
    parts.push(
      t("jobs.filesProgress", {
        done: (job.filesDone ?? 0) + (job.filesSkipped ?? 0),
        total: job.filesTotal ?? 0,
      })
    );
  }
  if ((job.filesSkipped ?? 0) > 0) {
    parts.push(t("jobs.skipped", { count: job.filesSkipped ?? 0 }));
  }
  if (job.move && (job.filesDeleted ?? 0) > 0) {
    parts.push(t("jobs.deleted", { count: job.filesDeleted ?? 0 }));
  }
  if (job.status === "running" && (job.speedBps ?? 0) > 0) {
    parts.push(
      t("jobs.speed", {
        speed: prettyBytes(job.speedBps ?? 0, { binary: true }),
      })
    );
  }
  if (job.status === "running" && (job.etaSeconds ?? 0) > 0) {
    parts.push(t("jobs.eta", { eta: formatEta(job.etaSeconds ?? 0) }));
  }
  return parts.join(" · ");
};

// Relatório do mover: itens já apagados da origem (máx. 5 nomes + resto).
const deletedItems = (job: BackgroundJob): string[] => {
  if (job.action !== "import" || !job.move) return [];
  const deleted = job.items.filter((i) => i.deleted).map((i) => i.src);
  if (deleted.length <= 5) return deleted;
  return [
    ...deleted.slice(0, 5),
    t("jobs.deletedMore", { count: deleted.length - 5 }),
  ];
};

const icon = (job: BackgroundJob) => {
  if (job.status === "done") return "check_circle";
  if (job.action === "import" && job.move) return "drive_file_move";
  if (job.status === "error") return "error";
  if (job.status === "cancelled") return "cancel";
  return {
    delete: "delete",
    copy: "content_copy",
    move: "drive_file_move",
    rename: "edit",
    import: "cloud_download",
  }[job.action];
};

const firstError = (job: BackgroundJob) =>
  job.items.find((i) => i.status === "error")?.error ?? "";

const canCancel = (job: BackgroundJob) =>
  job.status === "pending" || job.status === "running";
const canRetry = (job: BackgroundJob) =>
  job.status === "error" || job.status === "cancelled";

const run = async (job: BackgroundJob, action: () => Promise<unknown>) => {
  busy.value = new Set([...busy.value, job.id]);
  try {
    await action();
  } catch (err) {
    $showError?.(new Error(vaultErrorMessage(err)));
    await jobsStore.refresh();
  } finally {
    const next = new Set(busy.value);
    next.delete(job.id);
    busy.value = next;
  }
};

const cancel = (job: BackgroundJob) => run(job, () => jobsStore.cancel(job.id));
const retry = (job: BackgroundJob) => run(job, () => jobsStore.retry(job.id));
</script>

<style scoped>
.job-detail,
.job-deleted,
.job-note {
  font-size: 0.82em;
  color: var(--textPrimary);
  margin-top: 4px;
  overflow-wrap: anywhere;
}
.job-note {
  color: #ff7a1a;
}
.job-actions {
  display: flex;
  gap: 0.25em;
  margin-top: 2px;
}
.job-action {
  min-height: 2.25em;
  padding: 0.2em 0.7em;
}
.job-action i {
  vertical-align: middle;
  font-size: 1.15em;
}
</style>
