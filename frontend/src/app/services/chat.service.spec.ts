import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ChatService } from './chat.service';
import { AuthService } from './auth.service';
import { WebSocketService } from './websocket.service';
import { API, makeCurrentUser, makeUser } from '../../testing/fixtures';
import { ChatMessage } from '../models/chat.model';
import { ChatMessagePayload } from '../models/websocket.model';
import { CurrentUser } from '../models/user.model';

describe('ChatService', () => {
  let service: ChatService;
  let ws: WebSocketService;
  let http: HttpTestingController;
  let currentUser: ReturnType<typeof signal<CurrentUser | null>>;

  function payload(overrides: Partial<ChatMessagePayload> = {}): ChatMessagePayload {
    return {
      id: 100,
      user_id: 2,
      username: 'player2',
      steam_id: '76561198000000002',
      avatar_small: 'https://avatars.example/2.jpg',
      message: 'gg',
      achievements: [],
      created_at: '2026-12-01T12:00:00Z',
      ...overrides,
    };
  }

  beforeEach(() => {
    currentUser = signal<CurrentUser | null>(makeCurrentUser({ id: 1 }));
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: AuthService, useValue: { user: currentUser, getToken: () => null, isAuthenticated: () => true } },
      ],
    });
    service = TestBed.inject(ChatService);
    ws = TestBed.inject(WebSocketService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('loadMessages stores and returns the messages from GET /chat', () => {
    const msg: ChatMessage = { id: 1, user: makeUser(), message: 'hi', achievements: [], created_at: '2026-12-01T12:00:00Z' };
    let returned: ChatMessage[] | undefined;

    service.loadMessages().subscribe(m => (returned = m));
    const req = http.expectOne(`${API}/chat`);
    expect(req.request.method).toBe('GET');
    req.flush({ messages: [msg] });

    expect(returned).toEqual([msg]);
    expect(service.chatMessages()).toEqual([msg]);
  });

  it('loadMessages treats messages: null as an empty chat', () => {
    service.loadMessages().subscribe();
    http.expectOne(`${API}/chat`).flush({ messages: null });

    expect(service.chatMessages()).toEqual([]);
  });

  it('sendMessage posts { message } to /chat', () => {
    service.sendMessage('hello there').subscribe();
    const req = http.expectOne(`${API}/chat`);
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({ message: 'hello there' });
    req.flush({ message: {} });
  });

  it('appends WebSocket chat messages converted to the ChatMessage shape', () => {
    const badge = { id: 'pro', name: 'Pro', description: 'd', image_url: '/p.webp', is_positive: true, count: 2 };
    ws.chatMessage$.next(payload({ achievements: [badge] }));
    ws.chatMessage$.next(payload({ id: 101, avatar_small: '', achievements: null as never }));

    expect(service.chatMessages()).toEqual([
      {
        id: 100,
        user: {
          id: 2,
          steam_id: '76561198000000002',
          username: 'player2',
          avatar_url: 'https://avatars.example/2.jpg',
          avatar_small: 'https://avatars.example/2.jpg',
          profile_url: '',
        },
        message: 'gg',
        achievements: [badge],
        created_at: '2026-12-01T12:00:00Z',
      },
      expect.objectContaining({ id: 101, achievements: [], user: expect.objectContaining({ avatar_url: '', avatar_small: '' }) }),
    ]);
  });

  describe('unread count', () => {
    it('counts messages from other users while the chat is closed', () => {
      ws.chatMessage$.next(payload({ id: 1, user_id: 2 }));
      ws.chatMessage$.next(payload({ id: 2, user_id: 3 }));

      expect(service.unreadCount()).toBe(2);
    });

    it('does not count own messages', () => {
      ws.chatMessage$.next(payload({ user_id: 1 }));
      expect(service.unreadCount()).toBe(0);
    });

    it('does not count while no user is loaded', () => {
      currentUser.set(null);
      ws.chatMessage$.next(payload());
      expect(service.unreadCount()).toBe(0);
    });

    it('resets when the chat opens and stays at zero while it is open', () => {
      ws.chatMessage$.next(payload({ id: 1 }));
      service.setChatOpen(true);
      expect(service.unreadCount()).toBe(0);

      ws.chatMessage$.next(payload({ id: 2 }));
      expect(service.unreadCount()).toBe(0);
      // Messages are still appended while the chat is open.
      expect(service.chatMessages().map(m => m.id)).toEqual([1, 2]);

      service.setChatOpen(false);
      ws.chatMessage$.next(payload({ id: 3 }));
      expect(service.unreadCount()).toBe(1);
    });

    it('markAsRead resets the counter without opening the chat', () => {
      ws.chatMessage$.next(payload({ id: 1 }));
      service.markAsRead();
      ws.chatMessage$.next(payload({ id: 2 }));

      expect(service.unreadCount()).toBe(1);
    });
  });

  it('clearMessages empties the list', () => {
    ws.chatMessage$.next(payload());
    service.clearMessages();
    expect(service.chatMessages()).toEqual([]);
  });
});
