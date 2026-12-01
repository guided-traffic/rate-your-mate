import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { ChatComponent } from './chat.component';
import { ChatService } from '../../services/chat.service';
import { AchievementService } from '../../services/achievement.service';
import { WebSocketService } from '../../services/websocket.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeAchievement, makeCurrentUser, makeUser } from '../../../testing/fixtures';
import { ChatMessage } from '../../models/chat.model';
import { ChatMessagePayload } from '../../models/websocket.model';

describe('ChatComponent', () => {
  let fixture: ComponentFixture<ChatComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let chat: ChatService;
  let ws: WebSocketService;

  const me = makeCurrentUser({ id: 1, username: 'me' });

  function message(overrides: Partial<ChatMessage> = {}): ChatMessage {
    return { id: 1, user: makeUser({ id: 2, username: 'Alice' }), message: 'hi', achievements: [], created_at: new Date().toISOString(), ...overrides };
  }

  function payload(overrides: Partial<ChatMessagePayload> = {}): ChatMessagePayload {
    return {
      id: 50, user_id: 2, username: 'Alice', steam_id: 's', avatar_small: '', message: 'yo', achievements: [],
      created_at: new Date().toISOString(), ...overrides,
    };
  }

  beforeEach(() => {
    localStorage.clear();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      imports: [ChatComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    chat = TestBed.inject(ChatService);
    ws = TestBed.inject(WebSocketService);
    http.expectOne(`${API}/auth/me`).flush({ user: me });
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  function create(messages: ChatMessage[] = []): void {
    fixture = TestBed.createComponent(ChatComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
    http.expectOne({ url: `${API}/chat`, method: 'GET' }).flush({ messages });
    fixture.detectChanges();
  }

  it('shows the empty state for an empty chat', () => {
    create([]);
    expect(el.querySelector('.empty-state-title')!.textContent).toBe('Noch keine Nachrichten');
  });

  it('renders messages and marks own messages', () => {
    create([
      message({ id: 1, user: makeUser({ id: 2, username: 'Alice' }), message: 'hello' }),
      message({ id: 2, user: makeUser({ id: 1, username: 'me' }), message: 'hi Alice' }),
    ]);

    const rows = Array.from(el.querySelectorAll('.chat-message')).map(m => [
      m.querySelector('.username')!.textContent,
      m.querySelector('.message-text')!.textContent,
      m.classList.contains('own'),
    ]);
    expect(rows).toEqual([
      ['Alice', 'hello', false],
      ['me', 'hi Alice', true],
    ]);
  });

  it('does not count messages as unread while the chat page is open', () => {
    ws.chatMessage$.next(payload({ id: 1 }));
    expect(chat.unreadCount()).toBe(1);

    create([]);
    expect(chat.unreadCount()).toBe(0);

    ws.chatMessage$.next(payload({ id: 2, message: 'live' }));
    fixture.detectChanges();
    expect(chat.unreadCount()).toBe(0);
    // Live messages are appended to the list loaded from the server.
    expect(Array.from(el.querySelectorAll('.message-text')).map(m => m.textContent)).toEqual(['live']);

    fixture.destroy();
    ws.chatMessage$.next(payload({ id: 3 }));
    expect(chat.unreadCount()).toBe(1);
  });

  it('shows achievement badges with the cached description as tooltip', () => {
    const achievements = TestBed.inject(AchievementService);
    achievements.getAll().subscribe();
    http.expectOne(`${API}/achievements`).flush({
      achievements: [makeAchievement({ id: 'pro', description: 'Plays like a pro' })], positive: [], negative: [],
    });

    create([
      message({
        achievements: [
          { id: 'pro', name: 'Pro', description: '', image_url: '/pro.webp', is_positive: true, count: 2 },
          { id: 'rager', name: 'Rager', description: '', image_url: '', is_positive: false, count: 1 },
        ],
      }),
    ]);

    const badges = Array.from(el.querySelectorAll('.badge-wrapper'));
    expect(badges[0].querySelector('.badge')!.classList).toContain('positive');
    expect(badges[0].querySelector('.tooltip-description')!.textContent).toBe('Plays like a pro');
    expect(badges[1].querySelector('.badge')!.classList).toContain('negative');
    expect(badges[1].querySelector('.tooltip-name')!.textContent).toBe('Rager');
    expect(badges[1].querySelector('.tooltip-description')).toBeNull();
    expect(badges[1].querySelector('.badge-icon')).toBeNull();
  });

  describe('sending', () => {
    const input = () => el.querySelector<HTMLInputElement>('.chat-input input')!;
    const sendButton = () => el.querySelector<HTMLButtonElement>('.chat-input button')!;

    function type(text: string): void {
      input().value = text;
      input().dispatchEvent(new Event('input'));
      fixture.detectChanges();
    }

    /** NgForm registers its controls asynchronously; wait before typing. */
    async function createForm(): Promise<void> {
      create([]);
      await fixture.whenStable();
    }

    function submit(): void {
      el.querySelector('form')!.dispatchEvent(new Event('submit'));
      fixture.detectChanges();
    }

    it('disables sending for empty or whitespace-only input', async () => {
      await createForm();
      expect(sendButton().disabled).toBe(true);

      type('   ');
      expect(sendButton().disabled).toBe(true);
      submit();
      http.expectNone(`${API}/chat`);

      type('a');
      expect(sendButton().disabled).toBe(false);
    });

    it('posts the trimmed message and clears the input on success', async () => {
      await createForm();
      type('  hello world  ');
      submit();

      const req = http.expectOne({ url: `${API}/chat`, method: 'POST' });
      expect(req.request.body).toEqual({ message: 'hello world' });
      expect(sendButton().disabled).toBe(true);

      req.flush({ message: message() });
      fixture.detectChanges();
      await fixture.whenStable();

      expect(input().value).toBe('');
      expect(sendButton().disabled).toBe(true);
    });

    it('keeps the text when sending fails', async () => {
      await createForm();
      type('important');
      submit();

      http.expectOne({ url: `${API}/chat`, method: 'POST' }).flush({}, { status: 500, statusText: 'Server Error' });
      fixture.detectChanges();
      await fixture.whenStable();

      expect(input().value).toBe('important');
      expect(sendButton().disabled).toBe(false);
    });
  });

  describe('timestamps', () => {
    const NOW = new Date('2026-12-01T12:00:00Z');

    it.each([
      [30 * 1000, 'gerade eben'],
      [5 * 60 * 1000, 'vor 5 Min'],
      [59 * 60 * 1000, 'vor 59 Min'],
      [3 * 3600 * 1000, 'vor 3 Std'],
      [23 * 3600 * 1000 + 59 * 60 * 1000, 'vor 23 Std'],
    ])('formats a message %i ms old as "%s"', (ageMs, text) => {
      vi.useFakeTimers({ toFake: ['Date'] });
      vi.setSystemTime(NOW);
      create([message({ created_at: new Date(NOW.getTime() - ageMs).toISOString() })]);

      expect(el.querySelector('.timestamp')!.textContent).toBe(text);
    });

    it('shows day, month and time for messages older than a day', () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      vi.setSystemTime(NOW);
      // Local time (no zone suffix) keeps the expectation independent of the machine's time zone.
      create([message({ created_at: '2026-11-28T09:30:00' })]);

      expect(el.querySelector('.timestamp')!.textContent).toBe('28.11., 09:30');
    });
  });
});
