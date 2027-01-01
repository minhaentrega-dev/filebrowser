// Assinatura barata da listagem da pasta atual (não recursiva): se nada
// mudou, a atualização ao vivo não re-renderiza — sem piscar, sem perder
// seleção/scroll. Ordem importa (troca de ordenação muda a assinatura).
export function listingSignature(
  items:
    | readonly {
        name: string;
        size: number;
        modified: string;
        isDir: boolean;
      }[]
    | undefined
    | null
): string {
  if (!items) return "";
  let sig = `${items.length}`;
  for (const item of items) {
    sig += `\n${item.isDir ? "d" : "f"}|${item.name}|${item.size}|${item.modified}`;
  }
  return sig;
}
