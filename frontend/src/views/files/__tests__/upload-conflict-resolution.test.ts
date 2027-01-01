import { beforeEach, describe, expect, it, vi } from "vitest";
import FileListing from "@/views/files/FileListing.vue";
import UploadPrompt from "@/components/prompts/Upload.vue";

const harness = vi.hoisted(() => ({
  startFromFileList: vi.fn(async () => {}),
  startFromDrop: vi.fn(async () => {}),
  enqueueMany: vi.fn(),
  showHover: vi.fn(),
  closeHovers: vi.fn(),
  fileStore: {
    req: { items: [] },
    selected: [] as number[],
    selectedCount: 0,
    multiple: false,
    preselect: "",
  },
}));

vi.mock("@/stores/auth", () => ({
  useAuthStore: () => ({ user: null }),
}));
vi.mock("@/stores/clipboard", () => ({
  useClipboardStore: () => ({ items: [], $patch: vi.fn() }),
}));
vi.mock("@/stores/file", () => ({
  useFileStore: () => harness.fileStore,
}));
vi.mock("@/stores/layout", () => ({
  useLayoutStore: () => ({
    currentPrompt: null,
    showHover: harness.showHover,
    closeHovers: harness.closeHovers,
  }),
}));
vi.mock("@/stores/upload", () => ({
  useUploadStore: () => ({
    enqueueMany: harness.enqueueMany,
    beginPreparing: () => 1,
    updatePreparing: () => {},
    endPreparing: () => true,
  }),
}));
vi.mock("@/api", () => ({
  users: {},
  files: { fetch: vi.fn(async () => ({ items: [] })) },
}));
vi.mock("@/utils/constants", () => ({ enableExec: false }));
vi.mock("@/utils/auth", () => ({}));
vi.mock("@/router", () => ({ default: {} }));
vi.mock("@/i18n", () => ({ default: {} }));
vi.mock("@/utils/upload", () => ({
  startUploadFromFileList: harness.startFromFileList,
  startUploadFromDrop: harness.startFromDrop,
  checkConflict: vi.fn(async () => []),
}));
vi.mock("@/utils/css", () => ({ default: vi.fn() }));
vi.mock("@/utils/buttons", () => ({
  default: { loading: vi.fn(), done: vi.fn(), success: vi.fn() },
}));
vi.mock("@/components/header/HeaderBar.vue", () => ({ default: {} }));
vi.mock("@/components/header/Action.vue", () => ({ default: {} }));
vi.mock("@/components/Search.vue", () => ({ default: {} }));
vi.mock("@/components/files/ListingItem.vue", () => ({ default: {} }));
vi.mock("@/components/ContextMenu.vue", () => ({ default: {} }));
vi.mock("vue-router", () => ({
  useRoute: () => ({ path: "/files/target/" }),
  onBeforeRouteUpdate: vi.fn(),
}));
vi.mock("vue-i18n", async (importOriginal) => ({
  ...(await importOriginal<typeof import("vue-i18n")>()),
  useI18n: () => ({ t: (key: string) => key }),
}));
vi.mock("pinia", async (importOriginal) => ({
  ...(await importOriginal<typeof import("pinia")>()),
  storeToRefs: () => ({ req: { value: harness.fileStore.req } }),
}));
vi.mock("vue", async (importOriginal) => ({
  ...(await importOriginal<typeof import("vue")>()),
  inject: () => vi.fn(),
  watch: vi.fn(),
  onMounted: vi.fn(),
  onBeforeUnmount: vi.fn(),
  useSSRContext: () => ({ modules: new Set<string>() }),
}));

function setup(component: any) {
  return component.setup({}, { expose: vi.fn() });
}

describe("upload entry points (streaming)", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("window", {
      innerWidth: 1024,
      innerHeight: 768,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    });
    vi.stubGlobal("document", {
      getElementsByClassName: () => [],
    });
  });

  it("FileListing input delegates to the streaming starter", async () => {
    const bindings = setup(FileListing);
    const files = [{ name: "a.txt" }];
    await bindings.uploadInput({ currentTarget: { files } });
    expect(harness.startFromFileList).toHaveBeenCalledWith(
      files,
      "/files/target/"
    );
  });

  it("Upload prompt delegates to the streaming starter", async () => {
    const bindings = setup(UploadPrompt);
    const files = [{ name: "a.txt" }];
    await bindings.uploadInput({ currentTarget: { files } });
    expect(harness.startFromFileList).toHaveBeenCalledWith(
      files,
      "/files/target/"
    );
  });

  it("drop delegates to the streaming drop starter", async () => {
    const bindings = setup(FileListing);
    const dt = { files: [{ name: "a.txt" }], items: [] };
    await bindings.drop({
      preventDefault: vi.fn(),
      dataTransfer: dt,
      target: { classList: { contains: () => false }, parentElement: null },
    });
    expect(harness.startFromDrop).toHaveBeenCalledWith(dt, "/files/target/");
  });

  it("handleFiles enqueues in one batch with per-file overwrite flags", async () => {
    const actual =
      await vi.importActual<typeof import("@/utils/upload")>("@/utils/upload");
    const mk = (name: string, overwrite?: boolean): UploadEntry => ({
      file: { name, size: 12, type: "text/plain" } as File,
      name,
      size: 12,
      isDir: false,
      overwrite,
    });
    await actual.handleFiles(
      [mk("file-0.txt", true), mk("new-file.txt")],
      "/files/target/"
    );
    expect(harness.enqueueMany).toHaveBeenCalledTimes(1);
    const entries = harness.enqueueMany.mock.calls[0][0];
    expect(entries.map((e: any) => e.overwrite)).toEqual([true, false]);
    expect(entries.map((e: any) => e.path)).toEqual([
      "/files/target/file-0.txt",
      "/files/target/new-file.txt",
    ]);
  });
});
