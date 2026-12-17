import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { CollapsibleSectionComponent } from './collapsible-section.component';

@Component({
  standalone: true,
  imports: [CollapsibleSectionComponent],
  template: `
    <app-collapsible-section
      title="Webhooks"
      badgeText="2 active"
      badgeVariant="success"
      [(expanded)]="isOpen"
    >
      <button section-actions type="button" (click)="actionClicked = true">+ Add</button>
      <p class="body-marker">Inside Body</p>
    </app-collapsible-section>
  `,
})
class TestHostComponent {
  isOpen = false;
  actionClicked = false;
}

describe('CollapsibleSectionComponent', () => {
  let fixture: ComponentFixture<TestHostComponent>;
  let host: TestHostComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TestHostComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TestHostComponent);
    host = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('toggles expanded state and keeps body mounted in DOM', () => {
    const body = fixture.nativeElement.querySelector('.collapsible-body') as HTMLElement;
    const toggleBtn = fixture.nativeElement.querySelector(
      '.collapsible-toggle',
    ) as HTMLButtonElement;

    expect(host.isOpen).toBeFalse();
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('false');
    expect(body.hidden).toBeTrue();
    expect(body.textContent).toContain('Inside Body');

    toggleBtn.click();
    fixture.detectChanges();

    expect(host.isOpen).toBeTrue();
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('true');
    expect(body.hidden).toBeFalse();
  });

  it('does not toggle expansion when clicking header actions', () => {
    const actionBtn = fixture.nativeElement.querySelector('[section-actions]') as HTMLButtonElement;
    actionBtn.click();
    fixture.detectChanges();

    expect(host.actionClicked).toBeTrue();
    expect(host.isOpen).toBeFalse();
  });
});
