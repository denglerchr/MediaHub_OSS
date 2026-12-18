import { ChangeDetectionStrategy, Component, input, model } from '@angular/core';

export type CollapsibleBadgeVariant = 'neutral' | 'primary' | 'success' | 'warning' | 'danger';

@Component({
  selector: 'app-collapsible-section',
  standalone: true,
  templateUrl: './collapsible-section.component.html',
  styleUrls: ['./collapsible-section.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CollapsibleSectionComponent {
  private static nextSectionId = 0;

  readonly title = input('');
  readonly subtitle = input('');
  readonly expanded = model(false);
  readonly badgeText = input('');
  readonly badgeVariant = input<CollapsibleBadgeVariant>('neutral');
  readonly danger = input(false);

  readonly bodyId = `collapsible-body-${CollapsibleSectionComponent.nextSectionId++}`;

  toggle(): void {
    this.expanded.update((open) => !open);
  }
}
