import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { ImageZoomSwipeDirective } from './image-zoom-swipe.directive';
import { ImageZoomController } from '../utils/image-zoom.controller';

@Component({
  standalone: true,
  imports: [ImageZoomSwipeDirective],
  template: `
    <div
      class="zoom-host"
      style="width: 400px; height: 300px;"
      appImageZoomSwipe
      [zoomController]="zoom"
      [zoomEnabled]="zoomEnabled"
      [wheelZoomMode]="wheelZoomMode"
      (zoomChange)="zoomChanges = zoomChanges + 1"
    ></div>
  `,
})
class TestHostComponent {
  zoom = new ImageZoomController();
  zoomEnabled = true;
  wheelZoomMode: 'always' | 'ctrl' | 'disabled' = 'always';
  zoomChanges = 0;
}

describe('ImageZoomSwipeDirective', () => {
  let fixture: ComponentFixture<TestHostComponent>;
  let host: TestHostComponent;
  let el: HTMLElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TestHostComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TestHostComponent);
    host = fixture.componentInstance;
    fixture.detectChanges();
    el = fixture.debugElement.query(By.css('.zoom-host')).nativeElement;
  });

  function dispatchWheel(init: WheelEventInit = {}): WheelEvent {
    const event = new WheelEvent('wheel', {
      deltaY: -100,
      clientX: 200,
      clientY: 150,
      cancelable: true,
      bubbles: true,
      ...init,
    });
    el.dispatchEvent(event);
    return event;
  }

  it('zooms on bare wheel events in default "always" mode', () => {
    const event = dispatchWheel();

    expect(event.defaultPrevented).toBeTrue();
    expect(host.zoom.scale).toBeGreaterThan(1);
    expect(host.zoomChanges).toBe(1);
  });

  it('ignores bare wheel events in "ctrl" mode so scrolling continues', () => {
    host.wheelZoomMode = 'ctrl';
    fixture.detectChanges();

    const event = dispatchWheel();

    expect(event.defaultPrevented).toBeFalse();
    expect(host.zoom.scale).toBe(1);
    expect(host.zoomChanges).toBe(0);
  });

  it('zooms on ctrl+wheel events in "ctrl" mode', () => {
    host.wheelZoomMode = 'ctrl';
    fixture.detectChanges();

    const event = dispatchWheel({ ctrlKey: true });

    expect(event.defaultPrevented).toBeTrue();
    expect(host.zoom.scale).toBeGreaterThan(1);
    expect(host.zoomChanges).toBe(1);
  });

  it('zooms on meta+wheel events in "ctrl" mode', () => {
    host.wheelZoomMode = 'ctrl';
    fixture.detectChanges();

    const event = dispatchWheel({ metaKey: true });

    expect(event.defaultPrevented).toBeTrue();
    expect(host.zoom.scale).toBeGreaterThan(1);
    expect(host.zoomChanges).toBe(1);
  });

  it('ignores wheel events even with ctrlKey in "disabled" mode', () => {
    host.wheelZoomMode = 'disabled';
    fixture.detectChanges();

    const event = dispatchWheel({ ctrlKey: true });

    expect(event.defaultPrevented).toBeFalse();
    expect(host.zoom.scale).toBe(1);
    expect(host.zoomChanges).toBe(0);
  });

  it('ignores wheel events when zoomEnabled is false', () => {
    host.zoomEnabled = false;
    host.wheelZoomMode = 'always';
    fixture.detectChanges();

    const event = dispatchWheel({ ctrlKey: true });

    expect(event.defaultPrevented).toBeFalse();
    expect(host.zoom.scale).toBe(1);
    expect(host.zoomChanges).toBe(0);
  });
});
