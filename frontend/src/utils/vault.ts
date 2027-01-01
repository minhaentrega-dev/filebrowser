import { useJobsStore } from "@/stores/jobs";
import { useUploadStore } from "@/stores/upload";
import { useVaultStore } from "@/stores/vault";

// Trancar com upload/job rolando pode interromper o trabalho: pede
// confirmação só nesse caso. Retorna false se o usuário desistiu.
export async function lockVaultWithConfirm(
  confirmMessage: string
): Promise<boolean> {
  const busyWork =
    useUploadStore().pendingUploadCount > 0 || useJobsStore().hasActive;
  if (busyWork && !window.confirm(confirmMessage)) {
    return false;
  }
  await useVaultStore().lock();
  return true;
}
