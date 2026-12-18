import { CommonModule } from '@angular/common';
import { Component, OnInit, OnDestroy, ChangeDetectorRef, DestroyRef, inject } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import {
  FormBuilder,
  FormGroup,
  Validators,
  FormControl,
  ReactiveFormsModule,
} from '@angular/forms';
import { HttpEvent, HttpEventType, HttpResponse } from '@angular/common/http';
import { EMPTY, Subscription, of } from 'rxjs';
import { catchError, switchMap, take } from 'rxjs/operators';

import { CustomField, Database } from '../../../core/models';
import { DatabaseService } from '../../../core/services/database.service';
import { EntryService } from '../../../core/services/entry.service';
import { NotificationService } from '../../../core/services/notification.service';
import { extractEntriesCsvHeaderLine } from '../../../shared/utils/zip-csv-header';
import { ALL_MEDIA_FIELDS } from '../../../shared/utils/entry-domain';
import { extractHttpErrorMessage } from '../../../shared/utils/http-error';
import { PageHeaderComponent } from '../../../shared/components/page-header/page-header.component';
import { FileDragDropDirective } from '../../../shared/directives/file-drag-drop.directive';
import { FormatBytesPipe } from '../../../shared/pipes/format-bytes.pipe';

@Component({
  selector: 'app-import-page',
  templateUrl: './import-page.component.html',
  styleUrls: ['./import-page.component.css'],
  standalone: true,
  imports: [
    CommonModule,
    ReactiveFormsModule,
    RouterLink,
    PageHeaderComponent,
    FileDragDropDirective,
    FormatBytesPipe,
  ],
})
export class ImportPageComponent implements OnInit, OnDestroy {
  public currentDatabase: Database | null = null;
  public dbLoadError = false;
  private readonly destroyRef = inject(DestroyRef);
  private uploadSub?: Subscription;
  private isDestroyed = false;

  // --- Native Stepper State ---
  public currentStep = 1;

  // Forms
  public configStepForm: FormGroup;
  public mappingStepForm: FormGroup;

  // File & CSV State
  public selectedFile: File | null = null;
  public isParsingZip = false;
  public customCsvHeaders: string[] = [];

  // FE-050: exactly the CSV columns the backend parses as standard fields
  // (validateCSVHeaders, entryhandler/utils_import.go:126). The old list also hid
  // `created_at`, `updated_at` and `preview_filesize` — but
  // mapCustomFields (entryhandler/utils_import.go:292) treats every column after the
  // seven standard ones as *custom* unless it is a media field, so with
  // unmapped_fields:'fail' the import aborted right after the "Upload Successful!"
  // toast on archives carrying those columns. They are now visible in the mapping
  // step (map them to a custom field or let the config decide). Standard header
  // order matches validateCSVHeaders (utils_import.go:126).
  private readonly STANDARD_PREFIX_HEADERS = [
    'id',
    'filename',
    'timestamp',
    'filesize',
    'previewsize',
    'mime_type',
  ];

  // Upload State
  public isUploading = false;
  public uploadProgress = 0;
  public isUploadComplete = false;

  constructor(
    private route: ActivatedRoute,
    private router: Router,
    private fb: FormBuilder,
    private databaseService: DatabaseService,
    private entryService: EntryService,
    private notificationService: NotificationService,
    private cdr: ChangeDetectorRef,
  ) {
    this.configStepForm = this.fb.group({
      mode: ['generate_new', Validators.required],
      unmapped_fields: ['ignore', Validators.required],
    });

    this.mappingStepForm = this.fb.group({});
  }

  ngOnInit(): void {
    let hasInitialRoute = false;
    let activeDbId: string | null = null;

    this.route.paramMap
      .pipe(
        switchMap((params) => {
          const dbId = params.get('id');
          if (hasInitialRoute && dbId !== activeDbId) {
            this.resetImportState();
          }
          hasInitialRoute = true;
          activeDbId = dbId;

          if (!dbId) {
            this.currentDatabase = null;
            this.dbLoadError = true;
            this.cdr.markForCheck();
            return of(undefined);
          }

          this.dbLoadError = false;
          return this.databaseService.selectDatabase(dbId).pipe(
            catchError(() => {
              this.currentDatabase = null;
              this.dbLoadError = true;
              this.cdr.markForCheck();
              return EMPTY;
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((db) => {
        if (db === undefined) {
          return;
        }
        this.currentDatabase = db;
        this.dbLoadError = !db;
        this.cdr.markForCheck();
      });
  }

  private resetImportState(): void {
    this.uploadSub?.unsubscribe();
    this.uploadSub = undefined;
    this.isUploading = false;
    this.uploadProgress = 0;
    this.isUploadComplete = false;
    this.selectedFile = null;
    this.isParsingZip = false;
    this.customCsvHeaders = [];
    this.currentStep = 1;
    this.currentDatabase = null;
    this.configStepForm.reset({
      mode: 'generate_new',
      unmapped_fields: 'ignore',
    });
    this.buildMappingForm();
  }

  public trackByIndex(index: number): number {
    return index;
  }

  public trackByCustomFieldName(_index: number, field: CustomField): string {
    return field.name;
  }

  // --- Stepper Navigation ---

  public nextStep(): void {
    this.currentStep++;
  }

  public prevStep(): void {
    this.currentStep--;
  }

  // --- File Handling ---

  /**
   * Safely handles the raw browser event from the <input type="file"> element.
   */
  public onFileInputChange(event: Event): void {
    const element = event.target as HTMLInputElement;
    const fileList: FileList | null = element.files;

    if (fileList && fileList.length > 0) {
      this.onFileSelected(fileList[0]);
    }

    element.value = '';
  }

  public async onFileSelected(file: File): Promise<void> {
    if (!file.name.toLowerCase().endsWith('.zip')) {
      this.notificationService.showError('Please select a valid .zip archive.');
      return;
    }

    this.selectedFile = file;
    this.isParsingZip = true;
    if (!this.isDestroyed) {
      this.cdr.detectChanges();
    }

    try {
      const csvHeaderLine = await extractEntriesCsvHeaderLine(file);
      if (this.isDestroyed) {
        return;
      }

      if (csvHeaderLine === null) {
        this.notificationService.showError(
          'The archive does not contain an entries.csv file in the root folder.',
        );
        this.resetFile();
        return;
      }

      await this.extractCsvHeaders(csvHeaderLine);
    } catch (err) {
      // FE-042: `unknown` instead of `any`.
      console.error('Failed to parse ZIP:', err);
      if (!this.isDestroyed) {
        this.notificationService.showError(
          'Failed to read the ZIP archive. It might be corrupted.',
        );
        this.resetFile();
      }
    }
  }

  public resetFile(): void {
    this.selectedFile = null;
    this.isParsingZip = false;
    this.customCsvHeaders = [];
    this.currentStep = 1;
    if (!this.isDestroyed) {
      this.cdr.detectChanges();
    }
  }

  private async extractCsvHeaders(csvText: string): Promise<void> {
    const cleanedCsvText = csvText.replace(/^\uFEFF/, '');
    const PapaModule = await import('papaparse');
    if (this.isDestroyed) {
      return;
    }
    const Papa = PapaModule.default;

    Papa.parse(cleanedCsvText, {
      header: true,
      preview: 1,
      skipEmptyLines: true,
      complete: (results) => {
        if (this.isDestroyed) {
          return;
        }
        const allHeaders = results.meta.fields || [];
        const lowerHeaders = allHeaders.map((h) => h.toLowerCase());

        const prefixLen = this.STANDARD_PREFIX_HEADERS.length;
        const hasValidPrefix =
          lowerHeaders.length >= prefixLen + 1 &&
          this.STANDARD_PREFIX_HEADERS.every((expected, idx) => lowerHeaders[idx] === expected);
        const hasV4Trailer =
          lowerHeaders[prefixLen] === 'media_type' && lowerHeaders[prefixLen + 1] === 'status';
        const hasLegacyTrailer = lowerHeaders[prefixLen] === 'status';
        const hasValidStandardOrder = hasValidPrefix && (hasV4Trailer || hasLegacyTrailer);
        if (!hasValidStandardOrder) {
          this.notificationService.showError(
            `Invalid entries.csv header format. Expected first columns: ${this.STANDARD_PREFIX_HEADERS.join(', ')}, [media_type], status.`,
          );
          this.resetFile();
          return;
        }

        const renamedHeaders = (results.meta as { renamedHeaders?: Record<string, string> })
          .renamedHeaders;
        if (renamedHeaders && Object.keys(renamedHeaders).length > 0) {
          const firstDuplicate = Object.values(renamedHeaders)[0];
          this.notificationService.showError(
            `Invalid entries.csv: duplicate column header "${firstDuplicate}".`,
          );
          this.resetFile();
          return;
        }

        const seenHeaders = new Set<string>();
        const duplicateHeader = allHeaders.find((h) => {
          const lower = h.toLowerCase();
          if (seenHeaders.has(lower)) {
            return true;
          }
          seenHeaders.add(lower);
          return false;
        });
        if (duplicateHeader !== undefined) {
          this.notificationService.showError(
            `Invalid entries.csv: duplicate column header "${duplicateHeader}".`,
          );
          this.resetFile();
          return;
        }

        const hiddenHeaders = this.hiddenCsvHeaders();
        this.customCsvHeaders = allHeaders.filter(
          (header) => !hiddenHeaders.has(header.toLowerCase()),
        );

        this.buildMappingForm();
        this.isParsingZip = false;
        if (!this.isDestroyed) {
          this.cdr.detectChanges();
        }
      },
    });
  }

  /**
   * FE-050/N-D7: the CSV columns that can never become custom fields — the standard
   * entry fields (including optional v4.0 media_type) plus all unified media fields.
   */
  private hiddenCsvHeaders(): ReadonlySet<string> {
    return new Set([
      ...this.STANDARD_PREFIX_HEADERS,
      'media_type',
      'status',
      ...ALL_MEDIA_FIELDS,
    ]);
  }

  private buildMappingForm(): void {
    Object.keys(this.mappingStepForm.controls).forEach((key) => {
      this.mappingStepForm.removeControl(key);
    });

    this.customCsvHeaders.forEach((csvHeader) => {
      this.mappingStepForm.addControl(csvHeader, new FormControl(''));
    });
  }

  // --- Upload Logic ---

  public startImport(): void {
    if (!this.currentDatabase || !this.selectedFile) return;

    const custom_field_mapping: Record<string, string> = {};
    const mappingValues = this.mappingStepForm.value as Record<string, string>;
    const mappedTargets = new Set<string>();

    for (const csvHeader of Object.keys(mappingValues)) {
      const target = mappingValues[csvHeader];
      if (target) {
        if (mappedTargets.has(target)) {
          this.notificationService.showError(
            `Multiple CSV columns cannot be mapped to the same custom field ("${target}").`,
          );
          return;
        }
        mappedTargets.add(target);
        custom_field_mapping[csvHeader] = target;
      }
    }

    this.isUploading = true;
    this.uploadProgress = 0;

    const config = {
      mode: this.configStepForm.value.mode,
      unmapped_fields: this.configStepForm.value.unmapped_fields,
      custom_field_mapping: custom_field_mapping,
    };

    this.uploadSub?.unsubscribe();
    this.uploadSub = this.entryService
      .importEntries(this.currentDatabase.id, this.selectedFile, config)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (event: HttpEvent<unknown>) => {
          if (event.type === HttpEventType.UploadProgress && event.total) {
            this.uploadProgress = Math.round((100 * event.loaded) / event.total);
            this.cdr.markForCheck();
          } else if (event instanceof HttpResponse) {
            this.isUploading = false;
            this.isUploadComplete = true;
            this.notificationService.showSuccess('Archive uploaded successfully!');
            this.cdr.markForCheck();
          }
        },
        error: (err) => {
          this.isUploading = false;
          this.cdr.markForCheck();
          extractHttpErrorMessage(err, {
            prefix: 'Upload failed: ',
            fallback: 'An unexpected error occurred during the upload.',
          })
            .pipe(take(1), takeUntilDestroyed(this.destroyRef))
            .subscribe((msg) => this.notificationService.showError(msg));
        },
      });
  }

  public cancelUpload(): void {
    if (!this.isUploading) return;
    this.uploadSub?.unsubscribe();
    this.uploadSub = undefined;
    this.isUploading = false;
    this.uploadProgress = 0;
    this.notificationService.showInfo('Import upload cancelled.');
    if (!this.isDestroyed) {
      this.cdr.markForCheck();
    }
  }

  public navigateBack(): void {
    if (this.currentDatabase) {
      this.router.navigate(['/dashboard/settings', this.currentDatabase.id]);
    }
  }

  ngOnDestroy(): void {
    this.isDestroyed = true;
    this.uploadSub?.unsubscribe();
  }
}
