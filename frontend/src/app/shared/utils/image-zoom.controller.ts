export class ImageZoomController {
  public static readonly MIN_SCALE = 1;
  public static readonly MAX_SCALE = 5;
  public static readonly DOUBLE_CLICK_SCALE = 2;
  private static readonly ZOOM_EPSILON = 1.001;

  public scale = 1;
  public translateX = 0;
  public translateY = 0;
  public isPanning = false;

  private panStartX = 0;
  private panStartY = 0;
  private panOriginX = 0;
  private panOriginY = 0;
  private activePointerId: number | null = null;
  private pinchStartDist = 0;
  private pinchStartScale = 1;

  public get isZoomed(): boolean {
    return this.scale > ImageZoomController.ZOOM_EPSILON;
  }

  public get transformStyle(): string {
    if (!this.isZoomed && this.translateX === 0 && this.translateY === 0) {
      return 'none';
    }
    return `translate3d(${this.translateX}px, ${this.translateY}px, 0) scale(${this.scale})`;
  }

  public reset(): void {
    this.scale = 1;
    this.translateX = 0;
    this.translateY = 0;
    this.isPanning = false;
    this.activePointerId = null;
    this.pinchStartDist = 0;
  }

  public onWheel(event: WheelEvent, container: HTMLElement | null): boolean {
    if (!container) {
      return false;
    }
    event.preventDefault();
    const factor = event.deltaY < 0 ? 1.2 : 1 / 1.2;
    const nextScale = this.clampScale(this.scale * factor);
    this.zoomAtPoint(nextScale, event.clientX, event.clientY, container);
    return true;
  }

  public onDoubleClick(event: MouseEvent, container: HTMLElement | null): void {
    if (!container) {
      return;
    }
    event.preventDefault();
    if (this.isZoomed) {
      this.reset();
    } else {
      this.zoomAtPoint(
        ImageZoomController.DOUBLE_CLICK_SCALE,
        event.clientX,
        event.clientY,
        container,
      );
    }
  }

  public onPointerDown(event: PointerEvent): boolean {
    if (!this.isZoomed || this.isPanning || event.button !== 0) {
      return false;
    }
    this.isPanning = true;
    this.activePointerId = event.pointerId;
    this.panStartX = event.clientX;
    this.panStartY = event.clientY;
    this.panOriginX = this.translateX;
    this.panOriginY = this.translateY;
    return true;
  }

  public onPointerMove(event: PointerEvent, container: HTMLElement | null): boolean {
    if (!this.isPanning || this.activePointerId !== event.pointerId) {
      return false;
    }
    const dx = event.clientX - this.panStartX;
    const dy = event.clientY - this.panStartY;
    this.translateX = this.panOriginX + dx;
    this.translateY = this.panOriginY + dy;
    this.clampTranslation(container);
    return true;
  }

  public onPointerUp(event: PointerEvent): boolean {
    if (!this.isPanning || this.activePointerId !== event.pointerId) {
      return false;
    }
    this.isPanning = false;
    this.activePointerId = null;
    return true;
  }

  public onTouchStart(event: TouchEvent): boolean {
    if (event.touches.length === 2) {
      this.pinchStartDist = this.touchDistance(event.touches[0], event.touches[1]);
      this.pinchStartScale = this.scale;
      this.isPanning = false;
      this.activePointerId = null;
      return true;
    }
    return false;
  }

  public onTouchMove(event: TouchEvent, container: HTMLElement | null): boolean {
    if (event.touches.length === 2 && this.pinchStartDist > 0 && container) {
      event.preventDefault();
      const dist = this.touchDistance(event.touches[0], event.touches[1]);
      const nextScale = this.clampScale(this.pinchStartScale * (dist / this.pinchStartDist));
      const midX = (event.touches[0].clientX + event.touches[1].clientX) / 2;
      const midY = (event.touches[0].clientY + event.touches[1].clientY) / 2;
      this.zoomAtPoint(nextScale, midX, midY, container);
      return true;
    }
    return false;
  }

  public onTouchEnd(event: TouchEvent): void {
    if (event.touches.length < 2) {
      this.pinchStartDist = 0;
    }
  }

  private zoomAtPoint(
    nextScale: number,
    clientX: number,
    clientY: number,
    container: HTMLElement,
  ): void {
    if (nextScale <= ImageZoomController.ZOOM_EPSILON) {
      this.reset();
      return;
    }
    const rect = container.getBoundingClientRect();
    const offsetX = clientX - (rect.left + rect.width / 2);
    const offsetY = clientY - (rect.top + rect.height / 2);
    const ratio = nextScale / this.scale;
    this.translateX = offsetX - (offsetX - this.translateX) * ratio;
    this.translateY = offsetY - (offsetY - this.translateY) * ratio;
    this.scale = nextScale;
    this.clampTranslation(container);
  }

  private clampTranslation(container: HTMLElement | null): void {
    if (!container || !this.isZoomed) {
      this.translateX = 0;
      this.translateY = 0;
      return;
    }
    const maxX = Math.max(0, (container.clientWidth * (this.scale - 1)) / 2);
    const maxY = Math.max(0, (container.clientHeight * (this.scale - 1)) / 2);
    this.translateX = Math.min(Math.max(this.translateX, -maxX), maxX);
    this.translateY = Math.min(Math.max(this.translateY, -maxY), maxY);
  }

  private clampScale(scale: number): number {
    return Math.min(
      Math.max(Math.round(scale * 100) / 100, ImageZoomController.MIN_SCALE),
      ImageZoomController.MAX_SCALE,
    );
  }

  private touchDistance(a: Touch, b: Touch): number {
    return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
  }
}
