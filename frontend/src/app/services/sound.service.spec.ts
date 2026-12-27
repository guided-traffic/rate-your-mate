import { TestBed } from '@angular/core/testing';
import { PRELOAD_DELAY_MS, SoundService } from './sound.service';

class FakeAudio {
  static created: FakeAudio[] = [];
  static playResult: () => Promise<void> = () => Promise.resolve();

  preload = '';
  volume = 1;
  play = vi.fn(() => FakeAudio.playResult());

  constructor(public src: string) {
    FakeAudio.created.push(this);
  }

  cloneNode(): FakeAudio {
    return new FakeAudio(this.src);
  }
}

describe('SoundService', () => {
  let service: SoundService;

  beforeEach(() => {
    FakeAudio.created = [];
    FakeAudio.playResult = () => Promise.resolve();
    vi.stubGlobal('Audio', FakeAudio);
    vi.useFakeTimers();
    service = TestBed.inject(SoundService);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('leaves the line to the first page and preloads every sound from /sounds/<type>.mp3 later', () => {
    vi.advanceTimersByTime(PRELOAD_DELAY_MS - 1);
    expect(FakeAudio.created).toHaveLength(0);
    vi.advanceTimersByTime(1);
    expect(FakeAudio.created.map(a => [a.src, a.preload])).toEqual([
      ['/sounds/new-credit.mp3', 'auto'],
      ['/sounds/good-review.mp3', 'auto'],
      ['/sounds/bad-review.mp3', 'auto'],
      ['/sounds/review-given.mp3', 'auto'],
      ['/sounds/new-king.mp3', 'auto'],
    ]);
  });

  it.each([
    ['playNewCredit', '/sounds/new-credit.mp3'],
    ['playGoodReview', '/sounds/good-review.mp3'],
    ['playBadReview', '/sounds/bad-review.mp3'],
    ['playReviewGiven', '/sounds/review-given.mp3'],
    ['playNewKing', '/sounds/new-king.mp3'],
  ] as const)('%s plays a fresh clone of %s at half volume', (method, src) => {
    vi.advanceTimersByTime(PRELOAD_DELAY_MS);
    const preloaded = FakeAudio.created.length;

    service[method]();

    const clone = FakeAudio.created[preloaded];
    expect(FakeAudio.created).toHaveLength(preloaded + 1);
    expect(clone.src).toBe(src);
    expect(clone.volume).toBe(0.5);
    expect(clone.play).toHaveBeenCalledTimes(1);
    // The cached element itself is never played, so overlapping sounds work.
    expect(FakeAudio.created.slice(0, preloaded).every(a => a.play.mock.calls.length === 0)).toBe(true);
  });

  it('plays a sound that is needed before the preload', () => {
    service.playNewKing();

    const [cached, clone] = FakeAudio.created;
    expect(clone.src).toBe('/sounds/new-king.mp3');
    expect(clone.play).toHaveBeenCalledTimes(1);
    expect(cached.play).not.toHaveBeenCalled();

    vi.advanceTimersByTime(PRELOAD_DELAY_MS); // the other four; this one is there already
    expect(FakeAudio.created).toHaveLength(6);
  });

  it('plays nothing while sound is disabled and resumes when re-enabled', () => {
    vi.advanceTimersByTime(PRELOAD_DELAY_MS);
    const preloaded = FakeAudio.created.length;

    service.setSoundEnabled(false);
    service.playGoodReview();
    expect(service.isSoundEnabled()).toBe(false);
    expect(FakeAudio.created).toHaveLength(preloaded);

    service.setSoundEnabled(true);
    service.playGoodReview();
    expect(FakeAudio.created).toHaveLength(preloaded + 1);
  });

  it('swallows a playback rejection from the browser autoplay policy', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const blocked = new Error('NotAllowedError');
    FakeAudio.playResult = () => Promise.reject(blocked);

    expect(() => service.playNewKing()).not.toThrow();
    await Promise.resolve();
    await Promise.resolve();

    expect(warn).toHaveBeenCalledWith('Sound playback blocked:', blocked);
  });
});
