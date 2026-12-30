import { AbstractControl, ValidationErrors } from '@angular/forms';

/**
 * Like `Validators.required`, but also rejects whitespace-only strings.
 */
export function trimmedRequired(control: AbstractControl): ValidationErrors | null {
  const value: unknown = control.value;
  if (typeof value !== 'string' || value.trim().length === 0) {
    return { required: true };
  }
  return null;
}
