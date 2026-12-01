import { TestBed } from '@angular/core/testing';
import { NotificationsComponent } from './notifications.component';
import { NotificationService } from '../../services/notification.service';

describe('NotificationsComponent', () => {
  let service: NotificationService;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({ imports: [NotificationsComponent] });
    service = TestBed.inject(NotificationService);
  });

  afterEach(() => vi.useRealTimers());

  it('renders notifications with type and vote polarity classes', () => {
    service.error('Fehler', 'kaputt');
    service.voteReceived('Alice', 'Rage Quitter', 'https://avatars.example/a.jpg', false);
    const fixture = TestBed.createComponent(NotificationsComponent);
    fixture.detectChanges();

    const items = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('.notification'));
    expect(items).toHaveLength(2);

    expect(items[0].classList).toContain('notification-error');
    expect(items[0].querySelector('.notification-title')!.textContent).toBe('Fehler');
    expect(items[0].querySelector('.notification-message')!.textContent).toBe('kaputt');
    expect(items[0].querySelector('img')).toBeNull();
    expect(items[0].classList).not.toContain('negative');

    expect(items[1].classList).toContain('notification-vote');
    expect(items[1].classList).toContain('negative');
    expect(items[1].classList).not.toContain('positive');
    expect(items[1].querySelector('img')!.getAttribute('src')).toBe('https://avatars.example/a.jpg');
  });

  it('removes a notification via its close button', () => {
    service.info('one', '1');
    service.info('two', '2');
    const fixture = TestBed.createComponent(NotificationsComponent);
    fixture.detectChanges();
    const el: HTMLElement = fixture.nativeElement;

    el.querySelector<HTMLButtonElement>('.notification-close')!.click();
    fixture.detectChanges();

    expect(Array.from(el.querySelectorAll('.notification-title')).map(t => t.textContent)).toEqual(['two']);
  });

  it('removes notifications when they expire', () => {
    service.success('done', 'ok');
    const fixture = TestBed.createComponent(NotificationsComponent);
    fixture.detectChanges();

    vi.advanceTimersByTime(5000);
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).querySelector('.notification')).toBeNull();
  });
});
