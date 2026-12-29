import { Directive, ElementRef, EventEmitter, HostBinding, HostListener, Input, Output, inject } from '@angular/core';
import { ImageZoomController } from '../utils/image-zoom.controller';
import { detectHorizontalSwipe } from '../utils/entry-viewer.utils';

/**
 * Attaches shared image zoom/pan (wheel, double-click, drag pan, pinch) and
 * single-finger horizontal swipe navigation (locked while zoomed) to a media container.
 */
@Directive({
  selector: '[appImageZoomSwipe]',
  standalone: true,
})
export class ImageZoomSwipeDirective {
  @Input({ required: true }) zoomController!: ImageZoomController;
  @Input() zoomEnabled = false;

  @Output() zoomChange = new EventEmitter<void>();
  @Output() swipePrev = new EventEmitter<void>();
  @Output() swipeNext = new EventEmitter<void>();

  private readonly elRef = inject<ElementRef<HTMLElement>>(ElementRef);
  private swipeStartX: number | null = null;
  private swipeStartY: number | null = null;

  @HostBinding('class.zoomable')
  get isZoomableClass(): boolean {
    return this.zoomEnabled;
  }

  @HostBinding('class.is-zoomed')
  get isZoomedClass(): boolean {
    return this.zoomController?.isZoomed ?? false;
  }

  @HostBinding('class.is-panning')
  get isPanningClass(): boolean {
    return this.zoomController?.isPanning ?? false;
  }

  @HostListener('wheel', ['$event'])
  onWheel(event: WheelEvent): void {
    if (!this.zoomEnabled) {
      return;
    }
    if (this.zoomController.onWheel(event, this.elRef.nativeElement)) {
      this.zoomChange.emit();
    }
  }

  private isInteractiveTarget(target: EventTarget | null): boolean {
    return (
      target instanceof Element &&
      !!target.closest('video, audio, button, input, select, textarea, a[href], [role="button"]')
    );
  }

  @HostListener('dblclick', ['$event'])
  onDoubleClick(event: MouseEvent): void {
    if (!this.zoomEnabled || this.isInteractiveTarget(event.target)) {
      return;
    }
    this.zoomController.onDoubleClick(event, this.elRef.nativeElement);
    this.zoomChange.emit();
  }

  @HostListener('pointerdown', ['$event'])
  onPointerDown(event: PointerEvent): void {
    if (!this.zoomEnabled || this.isInteractiveTarget(event.target)) {
      return;
    }
    if (this.zoomController.onPointerDown(event)) {
      try {
        this.elRef.nativeElement.setPointerCapture?.(event.pointerId);
      } catch {
        // Ignore synthetic or inactive pointer capture errors.
      }
      this.zoomChange.emit();
    }
  }

  @HostListener('pointermove', ['$event'])
  onPointerMove(event: PointerEvent): void {
    if (!this.zoomEnabled) {
      return;
    }
    if (this.zoomController.onPointerMove(event, this.elRef.nativeElement)) {
      this.zoomChange.emit();
    }
  }

  @HostListener('pointerup', ['$event'])
  @HostListener('pointercancel', ['$event'])
  onPointerUp(event: PointerEvent): void {
    if (this.zoomController.onPointerUp(event)) {
      try {
        this.elRef.nativeElement.releasePointerCapture?.(event.pointerId);
      } catch {
        // Ignore synthetic or already-released pointer capture errors.
      }
      this.zoomChange.emit();
    }
  }

  @HostListener('touchstart', ['$event'])
  onTouchStart(event: TouchEvent): void {
    if (this.isInteractiveTarget(event.target)) {
      this.swipeStartX = null;
      this.swipeStartY = null;
      return;
    }
    if (this.zoomEnabled && this.zoomController.onTouchStart(event)) {
      this.swipeStartX = null;
      this.swipeStartY = null;
      return;
    }
    if (event.touches.length === 1 && !this.zoomController.isZoomed) {
      this.swipeStartX = event.touches[0].clientX;
      this.swipeStartY = event.touches[0].clientY;
    }
  }

  @HostListener('touchmove', ['$event'])
  onTouchMove(event: TouchEvent): void {
    if (this.zoomEnabled && this.zoomController.onTouchMove(event, this.elRef.nativeElement)) {
      this.zoomChange.emit();
    }
  }

  @HostListener('touchcancel', ['$event'])
  onTouchCancel(event: TouchEvent): void {
    this.zoomController.onTouchEnd(event);
    this.swipeStartX = null;
    this.swipeStartY = null;
  }

  @HostListener('touchend', ['$event'])
  onTouchEnd(event: TouchEvent): void {
    this.zoomController.onTouchEnd(event);
    if (
      this.swipeStartX === null ||
      this.swipeStartY === null ||
      this.zoomController.isZoomed ||
      event.changedTouches.length !== 1
    ) {
      this.swipeStartX = null;
      this.swipeStartY = null;
      return;
    }
    const dir = detectHorizontalSwipe(
      this.swipeStartX,
      this.swipeStartY,
      event.changedTouches[0].clientX,
      event.changedTouches[0].clientY,
    );
    this.swipeStartX = null;
    this.swipeStartY = null;
    if (dir === 'next') {
      this.swipeNext.emit();
    } else if (dir === 'prev') {
      this.swipePrev.emit();
    }
  }
}
