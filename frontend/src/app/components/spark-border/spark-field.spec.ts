import { MAX_SPARKS, SparkField } from './spark-field';

/** Deterministic stand-in for Math.random. */
function seeded(seed = 1): () => number {
  return () => (seed = (seed * 16807) % 2147483647) / 2147483647;
}

describe('SparkField', () => {
  it.each([
    [0, { x: 0, y: 0, nx: 0, ny: -1 }],
    [150, { x: 150, y: 0, nx: 0, ny: -1 }],
    [250, { x: 200, y: 50, nx: 1, ny: 0 }],
    [350, { x: 150, y: 100, nx: 0, ny: 1 }],
    [550, { x: 0, y: 50, nx: -1, ny: 0 }],
    [600, { x: 0, y: 0, nx: 0, ny: -1 }],
  ])('pointAt(%i) runs clockwise around a 200x100 card', (distance, expected) => {
    expect(new SparkField(200, 100).pointAt(distance)).toEqual(expected);
  });

  it('emits sparks on the border and moves the emitters', () => {
    const field = new SparkField(200, 100, seeded());
    const before = field.emitters();
    field.step(0.05);

    expect(field.sparks.length).toBeGreaterThan(0);
    for (const s of field.sparks) {
      expect(s.x === 0 || s.x === 200 || s.y === 0 || s.y === 100).toBe(true);
    }
    expect(field.emitters()).not.toEqual(before);
  });

  it('keeps the number of sparks bounded and lets every spark burn out', () => {
    const field = new SparkField(200, 100, seeded());
    for (let i = 0; i < 600; i++) {
      field.step(1 / 60);
      expect(field.sparks.length).toBeLessThanOrEqual(MAX_SPARKS);
    }
    expect(field.sparks.length).toBeGreaterThan(20);
    expect(field.sparks.every(s => s.age < s.life)).toBe(true);
  });

  it('does nothing until it knows the size of the card', () => {
    const field = new SparkField(0, 0, seeded());
    field.step(1);
    expect(field.sparks).toHaveLength(0);
    expect(field.emitters()).toEqual([]);
  });
});
