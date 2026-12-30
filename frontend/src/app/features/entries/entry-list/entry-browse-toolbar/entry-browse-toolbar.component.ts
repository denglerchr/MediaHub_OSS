import { CommonModule } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  EventEmitter,
  Input,
  Output,
  ViewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { EntryViewMode } from '../../../../core/services/user-preferences.service';
import { FilterChipDescriptor } from '../../entry-filter/entry-query.utils';

export interface ActiveChipItem {
  id: string;
  label: string;
  source: 'quick' | 'advanced' | 'sort';
  quickTokenIndex?: number;
  advancedChip?: FilterChipDescriptor;
}

@Component({
  selector: 'app-entry-browse-toolbar',
  standalone: true,
  imports: [CommonModule, FormsModule],
  templateUrl: './entry-browse-toolbar.component.html',
  styleUrls: ['./entry-browse-toolbar.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntryBrowseToolbarComponent {
  @ViewChild('quickSearchInput') quickSearchInput?: ElementRef<HTMLInputElement>;

  @Input() canView = false;
  @Input() quickSearchText = '';
  @Input() isQuickSearchPending = false;
  @Input() activeFiltersCount = 0;
  @Input() isFilterDrawerCollapsed = true;
  @Input() activeChips: ReadonlyArray<ActiveChipItem> = [];
  @Input() hasPlayableMediaTypes = false;
  @Input() hasCoordinateFields = false;
  @Input() effectiveViewMode: EntryViewMode = 'grid';

  @Output() quickSearchChange = new EventEmitter<string>();
  @Output() quickSearchEnter = new EventEmitter<void>();
  @Output() quickSearchEscape = new EventEmitter<void>();
  @Output() quickSearchClear = new EventEmitter<void>();
  @Output() toggleFilters = new EventEmitter<void>();
  @Output() removeChip = new EventEmitter<ActiveChipItem>();
  @Output() clearAllFilters = new EventEmitter<void>();
  @Output() openFullscreen = new EventEmitter<void>();
  @Output() viewModeChange = new EventEmitter<EntryViewMode>();

  public trackByChip(_index: number, chip: ActiveChipItem): string {
    return chip.id;
  }

  public focusSearch(): void {
    this.quickSearchInput?.nativeElement.focus();
  }

  public blurSearch(): void {
    this.quickSearchInput?.nativeElement.blur();
  }
}
