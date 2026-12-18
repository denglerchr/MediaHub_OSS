import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ReactiveFormsModule } from '@angular/forms';
import { createDefaultDatabaseConfig } from '../../../core/models';
import {
  buildDatabaseConfigFormGroup,
  DatabaseConfigFormGroup,
  DatabaseMediaConfigComponent,
  extractDatabaseConfig,
  patchDatabaseConfigFormGroup,
} from './database-media-config.component';

describe('DatabaseMediaConfigComponent', () => {
  let fixture: ComponentFixture<DatabaseMediaConfigComponent>;
  let component: DatabaseMediaConfigComponent;
  let formGroup: DatabaseConfigFormGroup;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ReactiveFormsModule, DatabaseMediaConfigComponent],
    }).compileComponents();

    formGroup = buildDatabaseConfigFormGroup();

    fixture = TestBed.createComponent(DatabaseMediaConfigComponent);
    component = fixture.componentInstance;
    component.formGroup = formGroup;
    fixture.detectChanges();
  });

  it('renders all 4 unified media cards with default allowed states and auto-conversion options', () => {
    const el: HTMLElement = fixture.nativeElement;
    const titles = Array.from(el.querySelectorAll('.policy-title')).map((h) =>
      h.textContent?.trim(),
    );
    expect(titles).toEqual(['Images', 'Audio', 'Video', 'Other files']);

    const imgOpts = Array.from(el.querySelectorAll('#auto_conversion_image option')).map((opt) =>
      opt.getAttribute('value'),
    );
    expect(imgOpts).toEqual(['', 'image/jpeg', 'image/webp', 'image/avif']);

    const audOpts = Array.from(el.querySelectorAll('#auto_conversion_audio option')).map((opt) =>
      opt.getAttribute('value'),
    );
    expect(audOpts).toEqual(['', 'audio/flac', 'audio/opus']);

    const vidOpts = Array.from(el.querySelectorAll('#auto_conversion_video option')).map((opt) =>
      opt.getAttribute('value'),
    );
    expect(vidOpts).toEqual(['', 'video/mp4', 'video/webm']);

    expect(el.textContent).toContain(
      'Stored as-is. Custom previews can still be uploaded manually per entry.',
    );
    expect(el.querySelector('.all-blocked-banner')).toBeNull();
  });

  it('updates form controls when toggling preview and changing auto-conversion', () => {
    const el: HTMLElement = fixture.nativeElement;
    const select = el.querySelector('#auto_conversion_video') as HTMLSelectElement;
    select.value = 'video/mp4';
    select.dispatchEvent(new Event('change'));

    const previewToggle = el.querySelector('#create_previews_video') as HTMLInputElement;
    previewToggle.click();
    fixture.detectChanges();

    const extracted = extractDatabaseConfig(formGroup);
    expect(extracted.video.auto_conversion).toBe('video/mp4');
    expect(extracted.video.create_preview).toBeFalse();
  });

  it('collapses media options when blocked and shows read-only warning when all 4 types are blocked', () => {
    const cfg = createDefaultDatabaseConfig();
    cfg.image.allowed = false;
    cfg.audio.allowed = false;
    cfg.video.allowed = false;
    cfg.generic.allowed = false;
    patchDatabaseConfigFormGroup(formGroup, cfg);
    fixture.detectChanges();

    const el: HTMLElement = fixture.nativeElement;
    expect(el.querySelector('#auto_conversion_image')).toBeNull();
    expect(el.querySelector('#create_previews_image')).toBeNull();
    expect(el.querySelector('.all-blocked-banner')?.textContent).toContain(
      'All media types are currently blocked',
    );
  });
});
