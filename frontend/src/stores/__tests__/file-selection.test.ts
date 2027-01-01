import { describe, expect, it } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { useFileStore } from "@/stores/file";

const makeReq = (n: number, prefix = "/files/") =>
  ({
    isDir: true,
    numDirs: 0,
    numFiles: n,
    items: Array.from({ length: n }, (_, i) => ({
      index: i,
      name: `f${i}.txt`,
      url: `${prefix}f${i}.txt`,
      isDir: false,
    })),
  }) as unknown as Resource;

function makeStore(n = 5) {
  setActivePinia(createPinia());
  const store = useFileStore();
  store.req = makeReq(n);
  return store;
}

describe("file selection", () => {
  it("selectAll selects every item and clearSelection empties", () => {
    const store = makeStore(5);
    store.selectAll();
    expect(store.selected).toEqual([0, 1, 2, 3, 4]);
    expect(store.selectedCount).toBe(5);
    store.clearSelection();
    expect(store.selected).toEqual([]);
  });

  it("selectRange merges interval without duplicates, either direction", () => {
    const store = makeStore(10);
    store.selected = [2];
    store.selectRange(2, 5);
    expect([...store.selected].sort((a, b) => a - b)).toEqual([2, 3, 4, 5]);
    store.selectRange(4, 1);
    expect([...store.selected].sort((a, b) => a - b)).toEqual([
      1, 2, 3, 4, 5,
    ]);
  });

  it("selectedSet gives O(1) membership", () => {
    const store = makeStore(3);
    store.selected = [1];
    expect(store.selectedSet.has(1)).toBe(true);
    expect(store.selectedSet.has(0)).toBe(false);
  });

  it("selection survives live-listing reload, matched by url", () => {
    const store = makeStore(5);
    store.selected = [1, 3];
    // Reload: one item gone, order shifted.
    const next = makeReq(4);
    (next.items as any[]).splice(0, 1);
    (next.items as any[]).forEach((item, i) => (item.index = i));
    store.updateRequest(next);
    expect(store.selected).toEqual([0, 2]); // f1, f3 at new indices
  });

  it("selectAll at scale stays fast (50k items)", () => {
    const store = makeStore(50000);
    const start = Date.now();
    store.selectAll();
    expect(store.selectedCount).toBe(50000);
    expect(store.selectedSet.has(49999)).toBe(true);
    expect(Date.now() - start).toBeLessThan(1000);
  });
});
