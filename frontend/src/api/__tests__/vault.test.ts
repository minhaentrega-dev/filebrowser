import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/stores/auth", () => ({
  useAuthStore: () => ({ jwt: "test" }),
}));
vi.mock("@/utils/auth", () => ({ renew: vi.fn(), logout: vi.fn() }));
vi.mock("@/utils/constants", () => ({ baseURL: "" }));

import {
  createVaultProvider,
  deleteVaultProvider,
  getVaultStatus,
  lockVault,
  normalizeStatus,
  startOAuth,
  testVaultProvider,
  unlockVault,
  updateVaultProvider,
  updateVaultSettings,
  vaultErrorMessage,
} from "../vault";
import { StatusError } from "../utils";

const fetchMock = vi.fn();

function jsonResponse(body: unknown, status = 200, headers = {}) {
  return {
    status,
    statusText: "",
    headers: { get: (name: string) => (headers as any)[name] ?? null },
    json: async () => body,
    text: async () => (typeof body === "string" ? body : JSON.stringify(body)),
  };
}

const lockedStatus = {
  enabled: true,
  unlocked: false,
  mounted: false,
  unlockedSince: null,
  autoLockMinutes: 60,
  autoLockAt: null,
  providers: [],
  events: [],
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubGlobal("fetch", fetchMock);
});

describe("vault api", () => {
  it("GET status normaliza campos ausentes", async () => {
    fetchMock.mockResolvedValue(jsonResponse({ enabled: true }));
    const status = await getVaultStatus();
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/vault/status",
      expect.objectContaining({ headers: expect.anything() })
    );
    expect(status).toEqual({
      enabled: true,
      unlocked: false,
      mounted: false,
      unlockedSince: null,
      autoLockMinutes: 0,
      autoLockAt: null,
      providers: [],
      events: [],
    });
    expect(normalizeStatus(lockedStatus).autoLockMinutes).toBe(60);
  });

  it("unlock manda a senha e devolve o status", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ ...lockedStatus, unlocked: true, mounted: true })
    );
    const status = await unlockVault("segredo");
    expect(status.unlocked).toBe(true);
    const [, opts] = fetchMock.mock.calls[0];
    expect(opts.method).toBe("POST");
    expect(JSON.parse(opts.body)).toEqual({ password: "segredo" });
  });

  it("senha errada vira StatusError 403", async () => {
    fetchMock.mockResolvedValue(jsonResponse("wrong password", 403));
    await expect(unlockVault("x")).rejects.toMatchObject({ status: 403 });
  });

  it("429 carrega o Retry-After", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse("slow down", 429, { "Retry-After": "30" })
    );
    const err = await unlockVault("x").catch((e) => e);
    expect(err).toBeInstanceOf(StatusError);
    expect(err.status).toBe(429);
    expect(err.retryAfter).toBe(30);
  });

  it("lock e settings (0 = nunca)", async () => {
    fetchMock.mockResolvedValue(jsonResponse(lockedStatus));
    await lockVault();
    expect(fetchMock.mock.calls[0][0]).toBe("/api/vault/lock");

    fetchMock.mockResolvedValue(
      jsonResponse({ ...lockedStatus, autoLockMinutes: 0 })
    );
    const status = await updateVaultSettings(0);
    expect(status.autoLockMinutes).toBe(0);
    const [url, opts] = fetchMock.mock.calls[1];
    expect(url).toBe("/api/vault/settings");
    expect(opts.method).toBe("PUT");
    expect(JSON.parse(opts.body)).toEqual({ autoLockMinutes: 0 });
  });

  it("CRUD de provedores usa os endpoints do contrato", async () => {
    const provider = {
      id: "p 1",
      name: "Backup",
      slug: "backup",
      type: "s3",
      primary: false,
      enabled: true,
      crypt: true,
      mounted: true,
      path: "/backup",
      fields: { bucket: "b" },
      hasSecret: true,
    };
    fetchMock.mockResolvedValue(jsonResponse(provider));
    await createVaultProvider({
      name: "Backup",
      type: "s3",
      crypt: true,
      fields: { bucket: "b", secretAccessKey: "s" },
    });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/vault/providers");
    expect(fetchMock.mock.calls[0][1].method).toBe("POST");

    fetchMock.mockResolvedValue(jsonResponse(provider));
    const updated = await updateVaultProvider("p 1", {
      name: "Backup",
      crypt: true,
      enabled: false,
      fields: { bucket: "b" },
    });
    expect(updated?.id).toBe("p 1");
    expect(fetchMock.mock.calls[1][0]).toBe("/api/vault/providers/p%201");
    expect(fetchMock.mock.calls[1][1].method).toBe("PUT");

    fetchMock.mockResolvedValue(jsonResponse("", 204));
    await deleteVaultProvider("p 1");
    expect(fetchMock.mock.calls[2][0]).toBe("/api/vault/providers/p%201");
    expect(fetchMock.mock.calls[2][1].method).toBe("DELETE");
  });

  it("teste de conexão por campos e por id", async () => {
    fetchMock.mockResolvedValue(jsonResponse({ ok: false, error: "nope" }));
    const byFields = await testVaultProvider({
      type: "sftp",
      fields: { host: "h", user: "u", password: "p" },
    });
    expect(byFields).toEqual({ ok: false, error: "nope" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/vault/providers/test");

    fetchMock.mockResolvedValue(jsonResponse({ ok: true }));
    const byId = await testVaultProvider({ id: "p1" });
    expect(byId.ok).toBe(true);
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ id: "p1" });
  });

  it("origem temporária: create e OAuth mandam temporary", async () => {
    fetchMock.mockResolvedValue(jsonResponse({ id: "tmp1", temporary: true }));
    const created = await createVaultProvider({
      name: "Drive (importação)",
      type: "drive",
      crypt: false,
      temporary: true,
      fields: { token: "{}" },
    });
    expect(created.temporary).toBe(true);
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({
      temporary: true,
      crypt: false,
    });

    fetchMock.mockResolvedValue(jsonResponse({ url: "https://auth" }));
    await startOAuth("drive", "Drive", "cid", "secret", true);
    expect(fetchMock.mock.calls[1][0]).toBe("/api/vault/oauth/start");
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({
      type: "drive",
      name: "Drive",
      clientId: "cid",
      clientSecret: "secret",
      temporary: true,
    });

    // Sem o parâmetro (settings): temporary=false explícito.
    fetchMock.mockResolvedValue(jsonResponse({ url: "https://auth" }));
    await startOAuth("dropbox", "Dropbox", "cid", "secret");
    expect(JSON.parse(fetchMock.mock.calls[2][1].body).temporary).toBe(false);
  });

  it("vaultErrorMessage extrai erro de JSON e mantém texto puro", () => {
    expect(vaultErrorMessage(new Error('{"error":"bucket não existe"}'))).toBe(
      "bucket não existe"
    );
    expect(vaultErrorMessage(new Error('{"message":"falhou"}'))).toBe("falhou");
    expect(vaultErrorMessage(new Error("texto puro"))).toBe("texto puro");
    // Regressão 1.7.1: 400 do backend vem com motivo entre parênteses;
    // a UI mostra o motivo, nunca o genérico "400 Bad Request".
    expect(
      vaultErrorMessage(
        new Error("400 Bad Request (SFTP precisa de host, usuário e senha)")
      )
    ).toBe("SFTP precisa de host, usuário e senha");
  });
});
