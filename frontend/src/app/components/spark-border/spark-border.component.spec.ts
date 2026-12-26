import { ComponentFixture, TestBed } from '@angular/core/testing';
import { SparkBorderComponent } from './spark-border.component';

describe('SparkBorderComponent', () => {
  let fixture: ComponentFixture<SparkBorderComponent>;
  let reducedMotion: boolean;
  let setVisible: (visible: boolean) => void;
  let disconnect: ReturnType<typeof vi.fn>;
  let frames: Map<number, FrameRequestCallback>;

  beforeEach(() => {
    reducedMotion = false;
    disconnect = vi.fn();
    frames = new Map();
    let nextFrame = 1;
    const ctx = {
      setTransform: vi.fn(), clearRect: vi.fn(), fillRect: vi.fn(), beginPath: vi.fn(), moveTo: vi.fn(),
      lineTo: vi.fn(), stroke: vi.fn(), createRadialGradient: () => ({ addColorStop: vi.fn() }),
    };
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(ctx as never);
    vi.stubGlobal('matchMedia', () => ({ matches: reducedMotion }));
    vi.stubGlobal('ResizeObserver', class {
      constructor(private callback: () => void) {}
      observe() { this.callback(); }
      disconnect = disconnect;
    });
    vi.stubGlobal('IntersectionObserver', class {
      constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
        setVisible = visible => callback([{ isIntersecting: visible }]);
      }
      observe() {}
      disconnect = disconnect;
    });
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      frames.set(nextFrame, cb);
      return nextFrame++;
    });
    vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id));
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function create(): void {
    fixture = TestBed.createComponent(SparkBorderComponent);
    fixture.detectChanges();
  }

  function runFrame(time: number): void {
    const [[id, callback]] = frames;
    frames.delete(id);
    callback(time);
  }

  it('animates only while it is on screen', () => {
    create();
    expect(frames.size).toBe(0);

    setVisible(true);
    setVisible(true);
    expect(frames.size).toBe(1);
    runFrame(0);
    runFrame(16);
    expect(frames.size).toBe(1);

    setVisible(false);
    expect(frames.size).toBe(0);
  });

  it('stops the animation and the observers on destroy', () => {
    create();
    setVisible(true);
    fixture.destroy();
    expect(frames.size).toBe(0);
    expect(disconnect).toHaveBeenCalledTimes(2);
  });

  it('stays still when the user prefers reduced motion', () => {
    reducedMotion = true;
    create();
    expect(HTMLCanvasElement.prototype.getContext).not.toHaveBeenCalled();
    expect(frames.size).toBe(0);
  });

  it('is hidden from assistive technology', () => {
    create();
    expect(fixture.nativeElement.getAttribute('aria-hidden')).toBe('true');
  });
});
