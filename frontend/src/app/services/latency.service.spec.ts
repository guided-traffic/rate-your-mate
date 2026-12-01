import { TestBed } from '@angular/core/testing';
import { LatencyService } from './latency.service';

describe('LatencyService', () => {
  let service: LatencyService;

  beforeEach(() => {
    service = TestBed.inject(LatencyService);
  });

  it('reports unknown before any sample', () => {
    expect(service.latency()).toBeNull();
    expect(service.latencyDisplay()).toBe('...');
    expect(service.latencyStatus()).toBe('unknown');
  });

  it('averages the samples and rounds to whole milliseconds', () => {
    service.recordLatency(10);
    service.recordLatency(21);

    expect(service.latency()).toBe(16); // 15.5 rounds up
    expect(service.latencyDisplay()).toBe('16ms');
  });

  it('only averages the last 10 samples', () => {
    service.recordLatency(1000);
    for (let i = 0; i < 10; i++) {
      service.recordLatency(50);
    }

    expect(service.latency()).toBe(50);
  });

  it.each([
    [0, 'good'],
    [99, 'good'],
    [100, 'medium'],
    [299, 'medium'],
    [300, 'slow'],
  ])('classifies %ims as %s', (ms, status) => {
    service.recordLatency(ms);
    expect(service.latencyStatus()).toBe(status);
  });

  it('reset forgets all samples', () => {
    service.recordLatency(42);
    service.reset();

    expect(service.latency()).toBeNull();
    expect(service.latencyStatus()).toBe('unknown');
  });
});
