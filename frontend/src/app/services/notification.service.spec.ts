import { TestBed } from '@angular/core/testing';
import { NotificationService } from './notification.service';

describe('NotificationService', () => {
  let service: NotificationService;

  beforeEach(() => {
    vi.useFakeTimers();
    service = TestBed.inject(NotificationService);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('assigns increasing ids and keeps insertion order', () => {
    service.info('a', 'first');
    service.success('b', 'second');

    expect(service.all().map(n => [n.id, n.type, n.title, n.message])).toEqual([
      [1, 'info', 'a', 'first'],
      [2, 'success', 'b', 'second'],
    ]);
  });

  it('dismisses success and info notifications after 5 seconds', () => {
    service.success('Saved', 'ok');

    vi.advanceTimersByTime(4999);
    expect(service.all()).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(service.all()).toHaveLength(0);
  });

  it('keeps errors for 8 seconds', () => {
    service.error('Oops', 'failed');

    vi.advanceTimersByTime(7999);
    expect(service.all()).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(service.all()).toHaveLength(0);
  });

  it('never auto-dismisses a notification with duration 0', () => {
    service.show({ type: 'info', title: 'Sticky', message: 'stays', duration: 0 });

    vi.advanceTimersByTime(60_000);
    expect(service.all()).toHaveLength(1);
  });

  it('dismiss removes only the given notification', () => {
    service.info('a', '1');
    service.info('b', '2');
    service.dismiss(1);

    expect(service.all().map(n => n.title)).toEqual(['b']);
    // The pending timer for the dismissed one must not remove anything else.
    vi.advanceTimersByTime(5000);
    expect(service.all()).toHaveLength(0);
  });

  it.each([
    [true, '🎉 Achievement erhalten!'],
    [false, '😅 Achievement erhalten'],
  ])('voteReceived (positive=%s) builds a vote notification', (isPositive, title) => {
    service.voteReceived('Alice', 'Pro Player', 'https://avatars.example/a.jpg', isPositive);

    expect(service.all()[0]).toEqual({
      id: 1,
      type: 'vote',
      title,
      message: 'Alice hat dir "Pro Player" gegeben!',
      avatar: 'https://avatars.example/a.jpg',
      isPositive,
      duration: 8000,
    });
    vi.advanceTimersByTime(8000);
    expect(service.all()).toHaveLength(0);
  });
});
