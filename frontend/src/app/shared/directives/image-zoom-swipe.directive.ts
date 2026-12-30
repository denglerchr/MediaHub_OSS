import {
  Directive,
  ElementRef,
  EventEmitter,
  HostBinding,
  HostListener,
  Input,
  NgZone,
  OnDestroy,
  OnInit,
  Output,
  Renderer2,
  inject,
} from '@angular/core';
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
export class ImageZoomSwipeDirective implements OnInit, OnDestroy {
  @Input({ required: true }) zoomController!: ImageZoomController;
  @Input() zoomEnabled = false;
  @Input() wheelZoomMode: 'always' | 'ctrl' | 'disabled' = 'always';

  @Output() zoomChange = new EventEmitter<void>();
  @Output() swipePrev = new EventEmitter<void>();
  @Output() swipeNext = new EventEmitter<void>();

  private readonly elRef = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly ngZone = inject(NgZone);
  private readonly renderer = inject(Renderer2);
  private swipeStartX: number | null = null;
  private swipeStartY: number | null = null;
  private unlisteners: Array<() => void> = [];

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

  ngOnInit(): void {
    const el = this.elRef.nativeElement;
    // Register high-frequency gesture listeners outside NgZone to avoid 60-120 Hz CD cycles.
    this.ngZone.runOutsideAngular(() => {
      this.unlisteners.push(
        this.renderer.listen(el, 'wheel', (event: WheelEvent) => {
          if (
            !this.zoomEnabled ||
            this.wheelZoomMode === 'disabled' ||
            (this.wheelZoomMode === 'ctrl' && !event.ctrlKey && !event.metaKey)
          ) {
            return;
          }
          if (this.zoomController.onWheel(event, el)) {
            this.ngZone.run(() => this.zoomChange.emit());
          }
        }),
        this.renderer.listen(el, 'pointermove', (event: PointerEvent) => {
          if (!this.zoomEnabled) {
            return;
          }
          if (this.zoomController.onPointerMove(event, el)) {
            this.ngZone.run(() => this.zoomChange.emit());
          }
        }),
        this.renderer.listen(el, 'touchmove', (event: TouchEvent) => {
          if (!this.zoomEnabled) {
            return;
          }
          if (this.zoomController.onTouchMove(event, el)) {
            this.ngZone.run(() => this.zoomChange.emit());
          }
        }),
      );
    });
  }

  ngOnDestroy(): void {
    for (const unlisten of this.unlisteners) {
      unlisten();
    }
    this.unlisteners = [];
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
    if (this.isInteractiveTarget(event.target) || event.touches.length !== 1) {
      this.swipeStartX = null;
      this.swipeStartY = null;
      if (this.zoomEnabled && event.touches.length >= 2) {
        const wasPanning = this.zoomController.isPanning;
        this.zoomController.onTouchStart(event);
        if (wasPanning && !this.zoomController.isPanning) {
          this.zoomChange.emit();
        }
      }
      return;
    }
    if (this.zoomEnabled && this.zoomController.onTouchStart(event)) {
      this.swipeStartX = null;
      this.swipeStartY = null;
      return;
    }
    if (!this.zoomController.isZoomed) {
      this.swipeStartX = event.touches[0].clientX;
      this.swipeStartY = event.touches[0].clientY;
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
