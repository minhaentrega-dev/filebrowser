import { beforeEach, describe, it, expect, vi } from "vitest";

vi.mock("@/stores/auth", () => ({
  useAuthStore: () => ({ jwt: "test" }),
}));
vi.mock("@/utils/auth", () => ({ renew: vi.fn(), logout: vi.fn() }));
vi.mock("@/utils/constants", () => ({ baseURL: "" }));

import { createImport, destCryptBlocker } from "../import";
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

describe("createImport (copiar vs mover)", () => {
  const fetchMock = vi.fn();
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockResolvedValue({
      status: 202,
      statusText: "",
      headers: { get: () => null },
      json: async () => ({ id: "job1", action: "import", move: true }),
      text: async () => "",
    });
  });

  it("move=true vai no payload (apaga da origem pós-verificação)", async () => {
    const job = await createImport({
      providerId: "p1",
      paths: ["/Fotos"],
      dest: "/Importados",
      move: true,
      overwrite: false,
      bwlimit: "",
    });
    expect(job.move).toBe(true);
    expect(fetchMock.mock.calls[0][0]).toBe("/api/import");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      providerId: "p1",
      paths: ["/Fotos"],
      dest: "/Importados",
      move: true,
      overwrite: false,
      bwlimit: "",
    });
  });

  it("move=false é copiar (mantém na origem)", async () => {
    await createImport({
      providerId: "p1",
      paths: ["/a.txt"],
      dest: "/Importados",
      move: false,
      overwrite: true,
      bwlimit: "5M",
    });
    expect(JSON.parse(fetchMock.mock.calls[0][1].body).move).toBe(false);
  });
});
