import { AfterViewInit, ChangeDetectionStrategy, Component, ElementRef, OnDestroy, inject, viewChild } from '@angular/core';
import { SparkField } from './spark-field';

/** How far sparks may fly beyond the card, in px. Keep equal to the inset in the styles. */
const SPILL = 24;
/** Longest simulated step, so a tab that was in the background does not jump. */
const MAX_STEP = 0.05;

/**
 * Lets sparks fly off the border of the positioned parent element. Purely
 * decorative: it takes no clicks, is hidden from assistive technology, pauses
 * off screen and stays still when the user prefers reduced motion.
 */
@Component({
  selector: 'app-spark-border',
  standalone: true,
  template: `<canvas #canvas></canvas>`,
  host: { 'aria-hidden': 'true' },
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: [`
    :host {
      position: absolute;
      inset: -24px;
      z-index: 2;
      pointer-events: none;
    }

    canvas {
      display: block;
      width: 100%;
      height: 100%;
    }
  `],
})
export class SparkBorderComponent implements AfterViewInit, OnDestroy {
  private host = inject<ElementRef<HTMLElement>>(ElementRef);
  private canvas = viewChild.required<ElementRef<HTMLCanvasElement>>('canvas');

  private ctx: CanvasRenderingContext2D | null = null;
  private field = new SparkField(0, 0);
  private frame: number | null = null;
  private lastTime: number | null = null;
  private resizeObserver?: ResizeObserver;
  private visibilityObserver?: IntersectionObserver;

  ngAfterViewInit(): void {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    this.ctx = this.canvas().nativeElement.getContext('2d');
    if (!this.ctx) return;

    this.resizeObserver = new ResizeObserver(() => this.resize());
    this.resizeObserver.observe(this.host.nativeElement);
    this.visibilityObserver = new IntersectionObserver(entries => {
      if (entries[entries.length - 1].isIntersecting) {
        this.start();
      } else {
        this.stop();
      }
    });
    this.visibilityObserver.observe(this.host.nativeElement);
  }

  ngOnDestroy(): void {
    this.stop();
    this.resizeObserver?.disconnect();
    this.visibilityObserver?.disconnect();
  }

  private resize(): void {
    const { clientWidth, clientHeight } = this.host.nativeElement;
    const ratio = Math.min(window.devicePixelRatio || 1, 2);
    const canvas = this.canvas().nativeElement;
    canvas.width = Math.round(clientWidth * ratio);
    canvas.height = Math.round(clientHeight * ratio);
    // Draw in CSS pixels with the origin at the card's top left corner.
    this.ctx!.setTransform(ratio, 0, 0, ratio, SPILL * ratio, SPILL * ratio);
    this.field.resize(clientWidth - 2 * SPILL, clientHeight - 2 * SPILL);
  }

  private start(): void {
    if (this.frame === null) {
      this.lastTime = null;
      this.frame = requestAnimationFrame(this.tick);
    }
  }

  private stop(): void {
    if (this.frame !== null) {
      cancelAnimationFrame(this.frame);
      this.frame = null;
    }
  }

  private tick = (time: number): void => {
    const dt = this.lastTime === null ? 0 : Math.min((time - this.lastTime) / 1000, MAX_STEP);
    this.lastTime = time;
    this.field.step(dt);
    this.draw(this.ctx!);
    this.frame = requestAnimationFrame(this.tick);
  };

  private draw(ctx: CanvasRenderingContext2D): void {
    const { clientWidth, clientHeight } = this.host.nativeElement;
    ctx.clearRect(-SPILL, -SPILL, clientWidth, clientHeight);
    ctx.globalCompositeOperation = 'lighter';
    ctx.lineCap = 'round';

    for (const p of this.field.emitters()) {
      const glow = ctx.createRadialGradient(p.x, p.y, 0, p.x, p.y, 16);
      glow.addColorStop(0, 'rgba(255, 244, 200, 0.95)');
      glow.addColorStop(0.3, 'rgba(255, 170, 50, 0.5)');
      glow.addColorStop(1, 'rgba(255, 90, 0, 0)');
      ctx.fillStyle = glow;
      ctx.fillRect(p.x - 16, p.y - 16, 32, 32);
    }

    for (const s of this.field.sparks) {
      // Cools down from almost white over orange to a fading red.
      const heat = 1 - s.age / s.life;
      ctx.strokeStyle = `hsla(${8 + 42 * heat}, 100%, ${48 + 37 * heat}%, ${Math.min(1, heat * 1.6)})`;
      ctx.lineWidth = 0.8 + 1.4 * heat;
      ctx.beginPath();
      ctx.moveTo(s.x, s.y);
      ctx.lineTo(s.x - s.vx * 0.05, s.y - s.vy * 0.05);
      ctx.stroke();
    }
  }
}
