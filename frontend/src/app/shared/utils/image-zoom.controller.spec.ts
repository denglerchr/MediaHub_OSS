import { ImageZoomController } from './image-zoom.controller';

describe('ImageZoomController', () => {
  function makeContainer(): HTMLElement {
    return {
      clientWidth: 400,
      clientHeight: 300,
      getBoundingClientRect: () => ({ left: 0, top: 0, width: 400, height: 300 }),
    } as unknown as HTMLElement;
  }

  it('toggles zoom on double-click and resets cleanly', () => {
    const zoom = new ImageZoomController();
    const el = makeContainer();

    expect(zoom.isZoomed).toBeFalse();
    expect(zoom.transformStyle).toBe('none');

    zoom.onDoubleClick(
      { clientX: 200, clientY: 150, preventDefault: () => {} } as MouseEvent,
      el,
    );
    expect(zoom.isZoomed).toBeTrue();
    expect(zoom.scale).toBe(2);
    expect(zoom.transformStyle).toContain('scale(2)');

    zoom.onDoubleClick(
      { clientX: 200, clientY: 150, preventDefault: () => {} } as MouseEvent,
      el,
    );
    expect(zoom.isZoomed).toBeFalse();
    expect(zoom.scale).toBe(1);
    expect(zoom.transformStyle).toBe('none');
  });

  it('clamps wheel zoom between 1x and 5x and clamps pan within bounds', () => {
    const zoom = new ImageZoomController();
    const el = makeContainer();

    for (let i = 0; i < 20; i++) {
      zoom.onWheel(
        { deltaY: -100, clientX: 200, clientY: 150, preventDefault: () => {} } as WheelEvent,
        el,
      );
    }
    expect(zoom.scale).toBe(ImageZoomController.MAX_SCALE);

    zoom.onPointerDown({ button: 0, pointerId: 1, clientX: 0, clientY: 0 } as PointerEvent);
    zoom.onPointerMove({ pointerId: 1, clientX: 5000, clientY: -5000 } as PointerEvent, el);
    zoom.onPointerUp({ pointerId: 1 } as PointerEvent);

    expect(zoom.isPanning).toBeFalse();
    expect(zoom.translateX).toBe(800); // 400 * (5 - 1) / 2
    expect(zoom.translateY).toBe(-600); // -(300 * (5 - 1) / 2)

    zoom.reset();
    expect(zoom.isZoomed).toBeFalse();
    expect(zoom.translateX).toBe(0);
    expect(zoom.translateY).toBe(0);
  });
});
