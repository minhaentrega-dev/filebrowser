import { defineStore } from "pinia";

export const useFileStore = defineStore("file", {
  // convert to a function
  state: (): {
    req: Resource | null;
    oldReq: Resource | null;
    reload: boolean;
    selected: number[];
    multiple: boolean;
    isFiles: boolean;
    preselect: string | null;
  } => ({
    req: null,
    oldReq: null,
    reload: false,
    selected: [],
    multiple: false,
    isFiles: false,
    preselect: null,
  }),
  getters: {
    selectedCount: (state) => state.selected.length,
    // O(1) membership for rendering huge folders (indexOf per item is O(n^2)).
    selectedSet: (state) => new Set(state.selected),
    // route: () => {
    //   const routerStore = useRouterStore();
    //   return routerStore.router.currentRoute;
    // },
    // isFiles: (state) => {
    //   const layoutStore = useLayoutStore();
    //   return !layoutStore.loading && state.route._value.name === "Files";
    // },
    isListing: (state) => {
      return state.isFiles && state?.req?.isDir;
    },
  },
  actions: {
    // no context as first argument, use `this` instead
    toggleMultiple() {
      this.multiple = !this.multiple;
    },
    updateRequest(value: Resource | null) {
      // Preserve selection across live-listing reloads, matched by URL. O(n).
      const selectedUrls = new Set(
        this.selected
          .map((i) => this.req?.items[i]?.url)
          .filter((url): url is string => !!url)
      );
      this.oldReq = this.req;
      this.req = value;

      if (!this.req?.items || selectedUrls.size === 0) {
        this.selected = [];
        return;
      }
      this.selected = this.req.items
        .filter((item) => selectedUrls.has(item.url))
        .map((item) => item.index);
    },
    selectAll() {
      if (!this.req?.items) return;
      this.selected = this.req.items.map((item) => item.index);
    },
    clearSelection() {
      this.selected = [];
    },
    selectRange(from: number, to: number) {
      const [lo, hi] = from <= to ? [from, to] : [to, from];
      const set = new Set(this.selected);
      for (let i = lo; i <= hi; i++) set.add(i);
      this.selected = [...set];
    },
    removeSelected(value: any) {
      const i = this.selected.indexOf(value);
      if (i === -1) return;
      this.selected.splice(i, 1);
    },
    // easily reset state using `$reset`
    clearFile() {
      this.$reset();
    },
  },
});
