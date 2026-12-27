import { Injectable } from '@angular/core';

const SOUNDS = ['new-credit', 'good-review', 'bad-review', 'review-given', 'new-king'] as const;
export type SoundType = (typeof SOUNDS)[number];

/** When all sounds are fetched ahead of use; one needed earlier is fetched on demand. */
export const PRELOAD_DELAY_MS = 5000;

@Injectable({
  providedIn: 'root'
})
export class SoundService {
  private audioCache = new Map<SoundType, HTMLAudioElement>();
  private soundEnabled = true;

  constructor() {
    // The sounds are 240 KB that would compete with the first page for the line
    setTimeout(() => SOUNDS.forEach(type => this.getAudio(type)), PRELOAD_DELAY_MS);
  }

  private getAudio(type: SoundType): HTMLAudioElement {
    let audio = this.audioCache.get(type);
    if (!audio) {
      audio = new Audio(`/sounds/${type}.mp3`);
      audio.preload = 'auto';
      this.audioCache.set(type, audio);
    }
    return audio;
  }

  play(type: SoundType): void {
    if (!this.soundEnabled) {
      return;
    }

    // Clone the audio element to allow overlapping sounds
    const audio = this.getAudio(type).cloneNode() as HTMLAudioElement;
    audio.volume = 0.5;
    audio.play().catch(err => {
      // Browser may block autoplay, that's okay
      console.warn('Sound playback blocked:', err);
    });
  }

  playNewCredit(): void {
    this.play('new-credit');
  }

  playGoodReview(): void {
    this.play('good-review');
  }

  playBadReview(): void {
    this.play('bad-review');
  }

  playReviewGiven(): void {
    this.play('review-given');
  }

  playNewKing(): void {
    this.play('new-king');
  }

  setSoundEnabled(enabled: boolean): void {
    this.soundEnabled = enabled;
  }

  isSoundEnabled(): boolean {
    return this.soundEnabled;
  }
}
