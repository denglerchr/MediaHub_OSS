import { Entry } from '../../core/models';
import { EntrySelectionController } from './entry-selection.controller';

describe('EntrySelectionController', () => {
  const entries = [1, 2, 3, 4].map((id) => ({ id }) as Entry);

  it('toggles single items, supports shift-range, and prunes invisible ids', () => {
    const ctrl = new EntrySelectionController();

    ctrl.toggle(entries[0], { shiftKey: false } as MouseEvent, entries);
    expect(Array.from(ctrl.selectedIds)).toEqual([1]);

    ctrl.toggle(entries[2], { shiftKey: true } as MouseEvent, entries);
    expect(Array.from(ctrl.selectedIds)).toEqual([1, 2, 3]);

    ctrl.prune([entries[1], entries[3]]);
    expect(Array.from(ctrl.selectedIds)).toEqual([2]);
    expect(ctrl.lastSelectedId).toBeNull();

    ctrl.toggle(entries[1], { shiftKey: false } as MouseEvent, entries);
    expect(ctrl.selectedIds.size).toBe(0);

    ctrl.clear();
    expect(ctrl.selectedIds.size).toBe(0);
  });
});
