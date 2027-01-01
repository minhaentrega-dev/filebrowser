import { describe, expect, it } from "vitest";
import { listingSignature } from "../listing";

const item = (name: string, size = 10, modified = "2027-01-01T00:00:00Z", isDir = false) => ({
  name,
  size,
  modified,
  isDir,
});

describe("listingSignature", () => {
  it("igual quando nada muda", () => {
    expect(listingSignature([item("a.txt"), item("b", 0, "2027-01-01T00:00:00Z", true)])).toBe(
      listingSignature([item("a.txt"), item("b", 0, "2027-01-01T00:00:00Z", true)])
    );
  });

  it("muda com arquivo novo, removido, tamanho ou mtime", () => {
    const base = listingSignature([item("a.txt")]);
    expect(listingSignature([item("a.txt"), item("c.txt")])).not.toBe(base);
    expect(listingSignature([])).not.toBe(base);
    expect(listingSignature([item("a.txt", 11)])).not.toBe(base);
    expect(listingSignature([item("a.txt", 10, "2027-01-02T00:00:00Z")])).not.toBe(base);
  });

  it("muda com reordenação e trata vazio/nulo", () => {
    expect(listingSignature([item("a"), item("b")])).not.toBe(
      listingSignature([item("b"), item("a")])
    );
    expect(listingSignature(null)).toBe("");
    expect(listingSignature(undefined)).toBe("");
  });
});
