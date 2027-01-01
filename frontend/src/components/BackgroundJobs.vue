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
              {{ $t(`jobs.${job.action}`) }} ·
              {{ $t("jobs.items", { done: job.done + job.failed, total: job.total }) }}
              · {{ percent(job) }}%
              <template v-if="job.status === 'done'">
                · {{ $t("jobs.done") }}
              </template>
              <template v-else-if="job.status === 'error'">
                · {{ $t("jobs.error") }}
              </template>
            </span>
            <button
              v-if="job.status === 'done' || job.status === 'error'"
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
          <div class="job-errors" v-if="job.failed > 0">
            {{ $t("jobs.failed", { count: job.failed }) }}:
            {{ firstError(job) }}
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from "vue";
import { useJobsStore } from "@/stores/jobs";
import type { BackgroundJob } from "@/api/jobs";

const jobsStore = useJobsStore();
const open = ref<boolean>(true);

watch(
  () => jobsStore.hasActive,
  (active) => {
    if (active) open.value = true;
  }
);

const percent = (job: BackgroundJob) =>
  job.total === 0 ? 100 : Math.round(((job.done + job.failed) / job.total) * 100);

const icon = (job: BackgroundJob) => {
  if (job.status === "done") return "check_circle";
  if (job.status === "error") return "error";
  return { delete: "delete", copy: "content_copy", move: "drive_file_move", rename: "edit" }[
    job.action
  ];
};

const firstError = (job: BackgroundJob) =>
  job.items.find((i) => i.status === "error")?.error ?? "";
</script>
