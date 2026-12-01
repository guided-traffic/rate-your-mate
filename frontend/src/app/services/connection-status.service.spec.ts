import type { Mock } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ConnectionStatusService } from './connection-status.service';
import { API } from '../../testing/fixtures';

describe('ConnectionStatusService', () => {
  let service: ConnectionStatusService;
  let http: HttpTestingController;
  let reload: Mock<() => void>;

  const HEALTH = `${API}/health`;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(ConnectionStatusService);
    http = TestBed.inject(HttpTestingController);
    reload = vi.fn<() => void>();
    vi.spyOn(service, 'reloadPage').mockImplementation(reload);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  /** Advances to the next health check and fails it. */
  function failHealthCheckAfter(ms: number): void {
    vi.advanceTimersByTime(ms - 1);
    http.expectNone(HEALTH);
    vi.advanceTimersByTime(1);
    http.expectOne(HEALTH).error(new ProgressEvent('error'));
  }

  it('is not disconnected initially and after the initial load', () => {
    expect(service.isDisconnected()).toBe(false);
    service.markInitialLoadComplete();
    expect(service.isDisconnected()).toBe(false);
  });

  it('setDisconnected switches to reconnecting and checks health after 2 s', () => {
    service.setDisconnected();

    expect(service.isDisconnected()).toBe(true);
    expect(service.currentReconnectAttempt()).toBe(1);

    vi.advanceTimersByTime(1999);
    http.expectNone(HEALTH);
    vi.advanceTimersByTime(1);
    const req = http.expectOne(HEALTH);
    expect(req.request.method).toBe('GET');
    expect(req.request.responseType).toBe('text');
    req.flush('OK');
  });

  it('backs off by factor 1.5 per attempt, capped at 10 s', () => {
    service.setDisconnected();

    failHealthCheckAfter(2000);
    expect(service.currentReconnectAttempt()).toBe(2);
    failHealthCheckAfter(3000);
    failHealthCheckAfter(4500);
    failHealthCheckAfter(6750);
    expect(service.currentReconnectAttempt()).toBe(5);
    failHealthCheckAfter(10000); // 2000 * 1.5^4 = 10125, capped
    failHealthCheckAfter(10000);

    expect(service.currentReconnectAttempt()).toBe(7);
    expect(service.isDisconnected()).toBe(true);
    expect(reload).not.toHaveBeenCalled();
  });

  it('never gives up: keeps retrying every 10 s after the former 10-attempt limit', () => {
    service.setDisconnected();
    [2000, 3000, 4500, 6750, 10000, 10000, 10000, 10000, 10000, 10000].forEach(d => failHealthCheckAfter(d));
    expect(service.currentReconnectAttempt()).toBe(11);

    for (let i = 0; i < 5; i++) {
      failHealthCheckAfter(10000);
    }
    expect(service.currentReconnectAttempt()).toBe(16);
    expect(service.isDisconnected()).toBe(true);

    vi.advanceTimersByTime(10000);
    http.expectOne(HEALTH).flush('OK');
    expect(reload).toHaveBeenCalledTimes(1);
    expect(service.isDisconnected()).toBe(false);
  });

  it('offers the reload action once the backoff reached its 10 s cap', () => {
    expect(service.showReloadAction()).toBe(false);
    service.setDisconnected();

    failHealthCheckAfter(2000);
    failHealthCheckAfter(3000);
    failHealthCheckAfter(4500);
    expect(service.currentReconnectAttempt()).toBe(4); // next delay 6750 ms
    expect(service.showReloadAction()).toBe(false);

    failHealthCheckAfter(6750);
    expect(service.currentReconnectAttempt()).toBe(5); // next delay 10000 ms (capped)
    expect(service.showReloadAction()).toBe(true);

    service.setConnected();
    expect(service.showReloadAction()).toBe(false);
  });

  it('reloads the page once the backend answers again', () => {
    service.setDisconnected();
    failHealthCheckAfter(2000);

    vi.advanceTimersByTime(3000);
    http.expectOne(HEALTH).flush('OK');

    expect(reload).toHaveBeenCalledTimes(1);
    expect(service.isDisconnected()).toBe(false);
    expect(service.currentReconnectAttempt()).toBe(0);
  });

  it('ignores repeated setDisconnected calls while a reconnect is pending', () => {
    service.setDisconnected();
    service.setDisconnected();
    service.setDisconnected();

    vi.advanceTimersByTime(2000);
    http.expectOne(HEALTH).flush('OK');
    expect(service.currentReconnectAttempt()).toBe(0);
  });

  it('setConnected cancels a pending reconnect', () => {
    service.setDisconnected();
    service.setConnected();

    expect(service.isDisconnected()).toBe(false);
    expect(service.currentReconnectAttempt()).toBe(0);
    vi.advanceTimersByTime(60_000);
    http.expectNone(HEALTH);
  });

  it('markInitialLoadComplete does not hide an ongoing disconnect', () => {
    service.setDisconnected();
    service.markInitialLoadComplete();

    expect(service.isDisconnected()).toBe(true);
    service.setConnected();
  });
});
