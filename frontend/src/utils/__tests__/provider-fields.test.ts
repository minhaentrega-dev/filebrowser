import { describe, expect, it } from "vitest";
import { buildProviderFields, textValue } from "../provider-fields";

// Regressão 1.7.0: conectar origem SFTP quebrava com
// "(intermediate value).trim is not a function" ao salvar/testar,
// porque input type="number" entrega a porta como number no v-model.
describe("provider-fields", () => {
  it("textValue normaliza number/null/undefined", () => {
    expect(textValue(22)).toBe("22");
    expect(textValue(0)).toBe("0");
    expect(textValue(null)).toBe("");
    expect(textValue(undefined)).toBe("");
    expect(textValue("  host  ")).toBe("host");
  });

  it("SFTP com porta numérica (v-model type=number) não quebra", () => {
    const defs = [
      { key: "host" },
      { key: "port" },
      { key: "user" },
      { key: "password" },
      { key: "path" },
    ];
    const fields = buildProviderFields(defs, {
      host: "u123.your-storagebox.de",
      port: "23", // number, como o Vue entrega
      user: "u123",
      password: "segredo",
      path: "",
    });
    expect(fields).toEqual({
      host: "u123.your-storagebox.de",
      port: "23",
      user: "u123",
      password: "segredo",
    });
  });

  it("porta como string e campos vazios/nulos", () => {
    const fields = buildProviderFields(
      [{ key: "port" }, { key: "token" }, { key: "clientId" }],
      { port: " 22 ", token: null, clientId: undefined }
    );
    expect(fields).toEqual({ port: "22" });
  });
});
