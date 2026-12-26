/** Upper limit of sparks alive at once per card; keeps several highlighted cards cheap. */
export const MAX_SPARKS = 160;

const SPARKS_PER_SECOND = 130;
const GRAVITY = 160; // px/s²
const EMITTERS = 2;
const EMITTER_SPEED = 260; // px/s along the border

interface Spark {
  x: number;
  y: number;
  vx: number;
  vy: number;
  age: number;
  life: number;
}

/** A point on the border and the direction pointing out of the card. */
export interface BorderPoint {
  x: number;
  y: number;
  nx: number;
  ny: number;
}

/**
 * The spark simulation, free of DOM access. Coordinates are relative to the
 * top left corner of a card of width x height.
 */
export class SparkField {
  readonly sparks: Spark[] = [];
  private travelled = 0;
  private due = 0;

  constructor(
    private width: number,
    private height: number,
    private random: () => number = Math.random,
  ) {}

  resize(width: number, height: number): void {
    this.width = width;
    this.height = height;
  }

  /** Current positions of the points that run around the border; none without a size. */
  emitters(): BorderPoint[] {
    if (this.width <= 0 || this.height <= 0) return [];
    const perimeter = 2 * (this.width + this.height);
    return Array.from({ length: EMITTERS }, (_, i) => this.pointAt(this.travelled + (i * perimeter) / EMITTERS));
  }

  /** The border point at the given distance, clockwise from the top left corner. */
  pointAt(distance: number): BorderPoint {
    const { width: w, height: h } = this;
    let d = distance % (2 * (w + h));
    if (d < w) return { x: d, y: 0, nx: 0, ny: -1 };
    d -= w;
    if (d < h) return { x: w, y: d, nx: 1, ny: 0 };
    d -= h;
    if (d < w) return { x: w - d, y: h, nx: 0, ny: 1 };
    d -= w;
    return { x: 0, y: h - d, nx: -1, ny: 0 };
  }

  /** Advances the simulation by dt seconds. */
  step(dt: number): void {
    if (this.width <= 0 || this.height <= 0) return;
    this.travelled = (this.travelled + EMITTER_SPEED * dt) % (2 * (this.width + this.height));

    for (let i = this.sparks.length - 1; i >= 0; i--) {
      const s = this.sparks[i];
      s.age += dt;
      if (s.age >= s.life) {
        this.sparks.splice(i, 1);
        continue;
      }
      s.vy += GRAVITY * dt;
      s.x += s.vx * dt;
      s.y += s.vy * dt;
    }

    this.due += SPARKS_PER_SECOND * dt;
    while (this.due >= 1) {
      this.due--;
      if (this.sparks.length < MAX_SPARKS) this.emit();
    }
  }

  private emit(): void {
    const r = this.random;
    // Most sparks fly off the running points, the rest crackles all around.
    const emitters = this.emitters();
    const from = r() < 0.75
      ? emitters[Math.floor(r() * emitters.length)]
      : this.pointAt(r() * 2 * (this.width + this.height));
    const out = 15 + r() * 65;
    const side = (r() - 0.5) * 110;
    this.sparks.push({
      x: from.x,
      y: from.y,
      vx: from.nx * out + from.ny * side,
      vy: from.ny * out + from.nx * side,
      age: 0,
      life: 0.25 + r() * 0.55,
    });
  }
}
