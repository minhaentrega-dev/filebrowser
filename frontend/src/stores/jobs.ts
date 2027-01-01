import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  cancelJob,
  createJob,
  listJobs,
  retryJob,
  type BackgroundJob,
  type JobAction,
} from "@/api/jobs";
import { useFileStore } from "./file";

// Painel de tarefas em segundo plano. Ao carregar/recarregar busca os jobs
// do servidor (GET /api/jobs) e mostra o estado; polling leve de 2s só
// enquanto houver job ativo e a aba estiver visível.
export const useJobsStore = defineStore("jobs", () => {
  const jobs = ref<BackgroundJob[]>([]);
  const dismissed = ref<Set<string>>(new Set());
  let timer: number | null = null;
  let started = false;

  const visibleJobs = computed(() => {
    const recent = Date.now() / 1000 - 600;
    return jobs.value
      .filter(
        (j) =>
          !dismissed.value.has(j.id) &&
          (j.status === "pending" ||
            j.status === "running" ||
            // Cancelado fica até dispensar (dá pra repetir); concluído/
            // com erro some sozinho depois de 10 min.
            j.status === "cancelled" ||
            (j.finishedAt ?? 0) > recent)
      )
      .slice(0, 5);
  });
  const hasActive = computed(() =>
    jobs.value.some((j) => j.status === "pending" || j.status === "running")
  );

  const applyJobs = (next: BackgroundJob[]) => {
    const prevActive = new Set(
      jobs.value
        .filter((j) => j.status === "pending" || j.status === "running")
        .map((j) => j.id)
    );
    jobs.value = next;
    // Job que terminou enquanto a aba estava aberta: atualiza a listagem.
    const justFinished = next.some(
      (j) =>
        prevActive.has(j.id) &&
        (j.status === "done" ||
          j.status === "error" ||
          j.status === "cancelled")
    );
    if (justFinished) {
      try {
        useFileStore().reload = true;
      } catch {
        /* fora da listagem */
      }
    }
    schedule();
  };

  const refresh = async () => {
    try {
      applyJobs(await listJobs());
    } catch {
      schedule();
    }
  };

  const schedule = () => {
    if (timer !== null) {
      window.clearTimeout(timer);
      timer = null;
    }
    if (!hasActive.value) return;
    timer = window.setTimeout(() => {
      if (document.visibilityState === "visible") {
        void refresh();
      } else {
        schedule();
      }
    }, 2000);
  };

  const start = () => {
    if (started) return;
    started = true;
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible" && hasActive.value) {
        void refresh();
      }
    });
    void refresh();
  };

  const enqueue = async (
    action: JobAction,
    items: { src: string; dst?: string; override?: boolean; rename?: boolean }[]
  ): Promise<BackgroundJob> => {
    const job = await createJob(action, items);
    dismissed.value.delete(job.id);
    jobs.value = [job, ...jobs.value.filter((j) => j.id !== job.id)];
    schedule();
    // Confirma o estado real logo em seguida (job rápido pode já ter acabado).
    window.setTimeout(() => void refresh(), 600);
    return job;
  };

  const dismiss = (id: string) => {
    dismissed.value = new Set([...dismissed.value, id]);
  };

  const applyOne = (job: BackgroundJob) => {
    dismissed.value.delete(job.id);
    jobs.value = [job, ...jobs.value.filter((j) => j.id !== job.id)];
    schedule();
  };

  const cancel = async (id: string): Promise<BackgroundJob> => {
    const job = await cancelJob(id);
    applyOne(job);
    void refresh();
    return job;
  };

  const retry = async (id: string): Promise<BackgroundJob> => {
    const job = await retryJob(id);
    applyOne(job);
    void refresh();
    return job;
  };

  return {
    jobs,
    visibleJobs,
    hasActive,
    start,
    refresh,
    enqueue,
    dismiss,
    cancel,
    retry,
  };
});
