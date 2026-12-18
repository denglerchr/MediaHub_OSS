import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  Input,
  OnChanges,
  SimpleChanges,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { filter, finalize, switchMap } from 'rxjs/operators';
import {
  ConfirmationModalData,
  CustomField,
  CustomFieldType,
  Database,
} from '../../../core/models';
import { DatabaseService } from '../../../core/services/database.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { validateCustomFieldName } from '../../../shared/utils/validation';

@Component({
  selector: 'app-database-custom-fields-editor',
  standalone: true,
  imports: [FormsModule],
  templateUrl: './database-custom-fields-editor.component.html',
  styleUrls: ['./database-custom-fields-editor.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseCustomFieldsEditorComponent implements OnChanges {
  private readonly databaseService = inject(DatabaseService);
  private readonly modalService = inject(ModalService);
  private readonly notificationService = inject(NotificationService);
  private readonly destroyRef = inject(DestroyRef);

  private readonly _database = signal<Database | undefined>(undefined);
  private readonly _canAdmin = signal(false);
  private readonly _embedded = signal(false);

  @Input()
  get database(): Database | undefined {
    return this._database();
  }
  set database(val: Database | undefined) {
    this._database.set(val);
  }

  @Input()
  get canAdmin(): boolean {
    return this._canAdmin();
  }
  set canAdmin(val: boolean) {
    this._canAdmin.set(val);
  }

  @Input()
  get embedded(): boolean {
    return this._embedded();
  }
  set embedded(val: boolean) {
    this._embedded.set(val);
  }

  public newFieldName = '';
  public newFieldType: CustomFieldType = 'TEXT';
  public newFieldIsIndexed = true;

  private readonly _editingFieldId = signal<number | null>(null);
  get editingFieldId(): number | null {
    return this._editingFieldId();
  }
  set editingFieldId(val: number | null) {
    this._editingFieldId.set(val);
  }

  public editingFieldName = '';
  public editingFieldIsIndexed = false;

  private readonly _isMutatingField = signal(false);
  get isMutatingField(): boolean {
    return this._isMutatingField();
  }
  set isMutatingField(val: boolean) {
    this._isMutatingField.set(val);
  }

  private mutationSeq = 0;

  ngOnChanges(changes: SimpleChanges): void {
    if (
      changes['database'] &&
      !changes['database'].firstChange &&
      changes['database'].previousValue?.id !== changes['database'].currentValue?.id
    ) {
      this.mutationSeq++;
      this._isMutatingField.set(false);
      this._editingFieldId.set(null);
      this.newFieldName = '';
      this.newFieldType = 'TEXT';
      this.newFieldIsIndexed = true;
    }
    if (!this.canAdmin) {
      this._editingFieldId.set(null);
    }
  }

  private validateCustomFieldName(name: string, excludeFieldId?: number): string | null {
    const existingNames = (this.database?.custom_fields ?? [])
      .filter((f) => f.id !== excludeFieldId)
      .map((f) => f.name);
    return validateCustomFieldName(name, existingNames);
  }

  onAddField(): void {
    if (this.isMutatingField || !this.database || !this.canAdmin) return;

    const trimmedName = this.newFieldName.trim();
    if (!trimmedName) return;

    const validationError = this.validateCustomFieldName(trimmedName);
    if (validationError) {
      this.notificationService.showError(validationError);
      return;
    }

    const seq = ++this.mutationSeq;
    this._isMutatingField.set(true);
    const targetDbId = this.database.id;
    const newField: CustomField = {
      name: trimmedName,
      type: this.newFieldType,
      is_indexed: this.newFieldIsIndexed,
    };

    this.databaseService
      .addCustomField(targetDbId, newField)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.mutationSeq) {
            this._isMutatingField.set(false);
          }
        }),
      )
      .subscribe({
        next: () => {
          if (this.database?.id !== targetDbId) {
            return;
          }
          this.newFieldName = '';
          this.newFieldType = 'TEXT';
          this.newFieldIsIndexed = true;
        },
        error: () => {},
      });
  }

  onStartEditField(field: CustomField): void {
    if (field.id === undefined) return;
    this._editingFieldId.set(field.id);
    this.editingFieldName = field.name;
    this.editingFieldIsIndexed = field.is_indexed || false;
  }

  onCancelEditField(): void {
    this._editingFieldId.set(null);
  }

  onSaveField(fieldId: number): void {
    if (this.isMutatingField || !this.database || !this.canAdmin) return;

    const trimmedName = this.editingFieldName.trim();
    if (!trimmedName) return;

    const validationError = this.validateCustomFieldName(trimmedName, fieldId);
    if (validationError) {
      this.notificationService.showError(validationError);
      return;
    }

    const seq = ++this.mutationSeq;
    this._isMutatingField.set(true);
    const targetDbId = this.database.id;
    this.databaseService
      .updateCustomField(targetDbId, fieldId, trimmedName, this.editingFieldIsIndexed)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.mutationSeq) {
            this._isMutatingField.set(false);
          }
        }),
      )
      .subscribe({
        next: () => {
          if (this.database?.id !== targetDbId || this.editingFieldId !== fieldId) {
            return;
          }
          this._editingFieldId.set(null);
        },
        error: () => {},
      });
  }

  onDeleteField(field: CustomField): void {
    if (this.isMutatingField || !this.database || !this.canAdmin || field.id === undefined) {
      return;
    }

    const dbId = this.database.id;
    const dbName = this.database.name;
    const fieldId = field.id;

    const modalData: ConfirmationModalData = {
      title: 'Confirm Custom Field Deletion',
      message: `This action will permanently delete the custom field '${field.name}' from database '${dbName}' and discard all entry data stored under this field. This action cannot be undone.`,
    };

    let seq = 0;
    this.modalService
      .confirm(modalData)
      .pipe(
        filter((confirmed): confirmed is true => Boolean(confirmed) && this.database?.id === dbId),
        switchMap(() => {
          seq = ++this.mutationSeq;
          this._isMutatingField.set(true);
          return this.databaseService.deleteCustomField(dbId, fieldId).pipe(
            finalize(() => {
              if (seq === this.mutationSeq) {
                this._isMutatingField.set(false);
              }
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        error: () => {},
      });
  }
}
