import { Entry } from '../../core/models';

/**
 * Pure controller managing multi-selection and Shift+click range selection
 * across the currently visible entry list.
 */
export class EntrySelectionController {
  public selectedIds = new Set<number>();
  public lastSelectedId: number | null = null;

  public toggle(entry: Entry, mouseEvent: MouseEvent, visibleEntries: readonly Entry[]): void {
    const entryId = entry.id;
    if (mouseEvent.shiftKey) {
      window.getSelection()?.removeAllRanges();
    }

    const next = new Set(this.selectedIds);
    let handledRange = false;

    if (mouseEvent.shiftKey && this.lastSelectedId !== null) {
      const lastIndex = visibleEntries.findIndex((e) => e.id === this.lastSelectedId);
      const currentIndex = visibleEntries.findIndex((e) => e.id === entryId);
      if (lastIndex !== -1 && currentIndex !== -1) {
        const start = Math.min(lastIndex, currentIndex);
        const end = Math.max(lastIndex, currentIndex);
        for (let i = start; i <= end; i++) {
          next.add(visibleEntries[i].id);
        }
        handledRange = true;
      }
    }

    if (!handledRange) {
      if (next.has(entryId)) {
        next.delete(entryId);
        this.lastSelectedId = null;
      } else {
        next.add(entryId);
        this.lastSelectedId = entryId;
      }
    }

    this.selectedIds = next;
  }

  public clear(): void {
    this.selectedIds = new Set<number>();
    this.lastSelectedId = null;
  }

  public prune(visibleEntries: readonly Entry[]): void {
    if (this.selectedIds.size === 0 && this.lastSelectedId === null) {
      return;
    }
    const visibleIds = new Set(visibleEntries.map((e) => e.id));
    let changed = false;
    const next = new Set<number>();
    for (const id of this.selectedIds) {
      if (visibleIds.has(id)) {
        next.add(id);
      } else {
        changed = true;
      }
    }
    if (changed) {
      this.selectedIds = next;
    }
    if (this.lastSelectedId !== null && !visibleIds.has(this.lastSelectedId)) {
      this.lastSelectedId = null;
    }
  }
}
