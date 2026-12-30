/**
 * Pure controller managing idle-mouse HUD & cursor auto-hide timers.
 */
export class HudAutoHideController {
  public isVisible = true;
  private isHoveringHud = false;
  private timer?: ReturnType<typeof setTimeout>;
  private stopped = false;

  constructor(
    private readonly timeoutMs: number,
    private readonly onVisibilityChange: () => void,
  ) {}

  public revealTemporarily(): void {
    if (this.stopped) {
      return;
    }
    this.isVisible = true;
    this.resetIdleTimer();
    this.onVisibilityChange();
  }

  public onHudMouseEnter(): void {
    this.isHoveringHud = true;
    this.isVisible = true;
    this.clearTimer();
  }

  public onHudMouseLeave(): void {
    this.isHoveringHud = false;
    this.resetIdleTimer();
  }

  public toggle(): void {
    if (this.stopped) {
      return;
    }
    this.isVisible = !this.isVisible;
    if (this.isVisible) {
      this.resetIdleTimer();
    } else {
      this.clearTimer();
    }
    this.onVisibilityChange();
  }

  public resetIdleTimer(): void {
    this.clearTimer();
    if (this.isHoveringHud || this.stopped) {
      return;
    }
    this.timer = setTimeout(() => {
      this.timer = undefined;
      if (!this.isHoveringHud && !this.stopped) {
        this.isVisible = false;
        this.onVisibilityChange();
      }
    }, this.timeoutMs);
  }

  public clearTimer(): void {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = undefined;
    }
  }

  public destroy(): void {
    this.stopped = true;
    this.clearTimer();
  }
}
