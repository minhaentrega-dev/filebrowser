import type { ProviderFields } from "@/api/vault";

// Valores do formulário de provedor nem sempre são string: input
// type="number" (porta do SFTP) faz o Vue entregar number via v-model,
// e campo limpo pode virar "" ou null. Nunca chamar .trim() direto.
export const textValue = (value: unknown): string =>
  String(value ?? "").trim();

export interface ProviderFieldDef {
  key: string;
}

// Monta os campos pra API: tudo texto (o backend guarda campos como
// string; porta como número causava 400 no decode), descarta vazio
// (opcional ou "manter segredo atual").
export const buildProviderFields = (
  defs: ProviderFieldDef[],
  values: Record<string, unknown>
): ProviderFields => {
  const fields: ProviderFields = {};
  for (const def of defs) {
    const raw = textValue(values[def.key]);
    if (raw === "") continue;
    fields[def.key] = raw;
  }
  return fields;
};
