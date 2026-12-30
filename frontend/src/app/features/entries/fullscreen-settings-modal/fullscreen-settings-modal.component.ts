import { CommonModule } from '@angular/common';
import { Component, DestroyRef, OnInit, inject } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormBuilder, FormGroup, ReactiveFormsModule, Validators } from '@angular/forms';
import { Database, FullscreenSettings } from '../../../core/models';
import { DatabaseService } from '../../../core/services/database.service';
import { ModalService } from '../../../core/services/modal.service';
import {
  DEFAULT_FULLSCREEN_PREFS,
  UserPreferencesService,
} from '../../../core/services/user-preferences.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';
import {
  OverlayFieldOption,
  STANDARD_OVERLAY_FIELDS,
  MEDIA_OVERLAY_FIELDS,
  buildCustomOverlayFieldOptions,
} from '../../../shared/utils/entry-viewer.utils';

export type { FullscreenSettings };

@Component({
  selector: 'app-fullscreen-settings-modal',
  templateUrl: './fullscreen-settings-modal.component.html',
  styleUrls: ['./fullscreen-settings-modal.component.css'],
  standalone: true,
  imports: [CommonModule, ReactiveFormsModule, ModalComponent, ToggleSwitchComponent],
})
export class FullscreenSettingsModalComponent implements OnInit {
  public static readonly MODAL_ID = 'fullscreenSettingsModal';

  public settingsForm: FormGroup;
  public currentDatabase: Database | null = null;
  public readonly standardOptions: readonly OverlayFieldOption[] = STANDARD_OVERLAY_FIELDS;
  public readonly mediaOptions: readonly OverlayFieldOption[] = MEDIA_OVERLAY_FIELDS;
  public customOptions: OverlayFieldOption[] = [];
  public selectedOverlayFields = new Set<string>();

  private readonly destroyRef = inject(DestroyRef);
  private readonly databaseService = inject(DatabaseService);
  private readonly userPreferences = inject(UserPreferencesService);

  constructor(
    private fb: FormBuilder,
    private modalService: ModalService,
  ) {
    this.settingsForm = this.fb.group({
      mode: [DEFAULT_FULLSCREEN_PREFS.mode],
      source: [DEFAULT_FULLSCREEN_PREFS.source],
      delaySeconds: [
        DEFAULT_FULLSCREEN_PREFS.delaySeconds,
        [Validators.required, Validators.min(1), Validators.max(86400)],
      ],
      entryLimit: [
        DEFAULT_FULLSCREEN_PREFS.entryLimit,
        [Validators.required, Validators.min(1), Validators.max(1000), Validators.pattern(/^\d+$/)],
      ],
      shuffle: [DEFAULT_FULLSCREEN_PREFS.shuffle],
      repeat: [DEFAULT_FULLSCREEN_PREFS.repeat],
      overlayVisibility: [DEFAULT_FULLSCREEN_PREFS.overlayVisibility],
    });
  }

  public get isSlideshowMode(): boolean {
    return this.settingsForm.get('mode')?.value === 'slideshow';
  }

  ngOnInit(): void {
    this.databaseService.selectedDatabase$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((db) => {
        this.currentDatabase = db;
        this.rebuildOverlayOptions(db);
      });

    this.settingsForm
      .get('mode')
      ?.valueChanges.pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((mode) => this.syncDelayControlEnabled(mode));

    this.modalService
      .getModalEvents(FullscreenSettingsModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open') {
          this.hydrateFromPrefs();
        }
      });
  }

  private syncDelayControlEnabled(mode: string): void {
    const ctrl = this.settingsForm.get('delaySeconds');
    if (!ctrl) {
      return;
    }
    if (mode === 'manual') {
      ctrl.disable({ emitEvent: false });
    } else {
      ctrl.enable({ emitEvent: false });
    }
  }

  private rebuildOverlayOptions(db: Database | null): void {
    this.customOptions = buildCustomOverlayFieldOptions(db?.custom_fields ?? []);
  }

  private hydrateFromPrefs(): void {
    const db = this.currentDatabase;
    const prefs = db
      ? this.userPreferences.getFullscreenPrefs(db.id, db.custom_fields)
      : { ...DEFAULT_FULLSCREEN_PREFS };
    this.settingsForm.reset({
      mode: prefs.mode,
      source: prefs.source,
      delaySeconds: prefs.delaySeconds,
      entryLimit: prefs.entryLimit,
      shuffle: prefs.shuffle,
      repeat: prefs.repeat,
      overlayVisibility: prefs.overlayVisibility,
    });
    this.syncDelayControlEnabled(prefs.mode);
    this.selectedOverlayFields = new Set(prefs.overlayFields);
  }

  public toggleOverlayField(key: string): void {
    if (this.selectedOverlayFields.has(key)) {
      this.selectedOverlayFields.delete(key);
    } else {
      this.selectedOverlayFields.add(key);
    }
  }

  public selectAllOverlayFields(): void {
    this.selectedOverlayFields = new Set(
      [...this.standardOptions, ...this.mediaOptions, ...this.customOptions].map((o) => o.key),
    );
  }

  public clearOverlayFields(): void {
    this.selectedOverlayFields.clear();
  }

  onSubmit(): void {
    if (this.settingsForm.invalid) {
      this.settingsForm.markAllAsTouched();
      return;
    }

    const v = this.settingsForm.getRawValue();
    const settings: FullscreenSettings = {
      mode: v.mode,
      source: v.source,
      delaySeconds: Number(v.delaySeconds),
      entryLimit: Number(v.entryLimit),
      shuffle: !!v.shuffle,
      repeat: !!v.repeat,
      overlayVisibility: v.overlayVisibility,
      overlayFields: Array.from(this.selectedOverlayFields),
    };

    if (this.currentDatabase) {
      this.userPreferences.setFullscreenPrefs(this.currentDatabase.id, settings);
    }

    this.modalService.close(FullscreenSettingsModalComponent.MODAL_ID, settings);
  }

  closeModal(): void {
    this.modalService.close(FullscreenSettingsModalComponent.MODAL_ID, null);
  }
}
