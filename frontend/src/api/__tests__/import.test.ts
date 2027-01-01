import { describe, it, expect, vi } from "vitest";

vi.mock("@/stores/auth", () => ({
  useAuthStore: () => ({ jwt: "test" }),
}));
vi.mock("@/utils/auth", () => ({ renew: vi.fn(), logout: vi.fn() }));
vi.mock("@/utils/constants", () => ({ baseURL: "" }));

import { destCryptBlocker } from "../import";
import type { VaultProviderSummary } from "../vault";

const provider = (
  partial: Partial<VaultProviderSummary>
): VaultProviderSummary => ({
  id: "1",
  name: "Provedor",
  slug: "provedor",
  type: "drive",
  primary: false,
  enabled: true,
  crypt: false,
  mounted: true,
  path: "/provedor",
  ...partial,
});

const primary = provider({
  id: "0",
  name: "Storage Box",
  slug: "principal",
  type: "s3",
  primary: true,
  crypt: true,
  path: "/",
});
const drive = provider({
  id: "2",
  name: "Meu Drive",
  slug: "drive",
  path: "/drive",
});
const backup = provider({
  id: "3",
  name: "Backup",
  slug: "backup",
  type: "s3",
  crypt: true,
  path: "/backup",
});
const providers = [primary, drive, backup];

describe("destCryptBlocker (cifra obrigatória na importação)", () => {
  it("destino no cofre principal é liberado", () => {
    expect(destCryptBlocker("/Importados", providers)).toBeNull();
    expect(destCryptBlocker("/", providers)).toBeNull();
    expect(destCryptBlocker("Importados/Fotos", providers)).toBeNull();
  });

  it("destino dentro de provedor sem crypt bloqueia", () => {
    expect(destCryptBlocker("/drive", providers)?.id).toBe("2");
    expect(destCryptBlocker("/drive/Fotos", providers)?.id).toBe("2");
  });

  it("destino dentro de provedor com crypt é liberado", () => {
    expect(destCryptBlocker("/backup/Importados", providers)).toBeNull();
  });

  it("slug parecido não confunde (prefixo precisa ser pasta inteira)", () => {
    expect(destCryptBlocker("/drive2/Fotos", providers)).toBeNull();
  });

  it("principal sem crypt bloqueia a raiz", () => {
    const semCrypt = [{ ...primary, crypt: false }, drive];
    expect(destCryptBlocker("/Importados", semCrypt)?.id).toBe("0");
    // Mas pasta de outro provedor cifrado continua liberada.
    expect(
      destCryptBlocker("/backup/x", [{ ...primary, crypt: false }, backup])
    ).toBeNull();
  });
});
