import { describe, it, expect, vi } from "vitest";

vi.mock("@/stores/auth", () => ({
  useAuthStore: () => ({ jwt: "test" }),
}));
vi.mock("@/utils/auth", () => ({ renew: vi.fn(), logout: vi.fn() }));
vi.mock("@/utils/constants", () => ({ baseURL: "" }));

import { toVirtualPath } from "../jobs";

describe("toVirtualPath (jobs em segundo plano)", () => {
  it("remove o prefixo /files e decodifica segmentos", () => {
    expect(toVirtualPath("/files/pasta/arquivo.txt")).toBe("/pasta/arquivo.txt");
    expect(toVirtualPath("/files/minha%20pasta/a%20b.txt")).toBe(
      "/minha pasta/a b.txt"
    );
    expect(toVirtualPath("/files/100%25.txt")).toBe("/100%.txt");
  });
  it("raiz vira /", () => {
    expect(toVirtualPath("/files/")).toBe("/");
    expect(toVirtualPath("/files")).toBe("/");
  });
});
