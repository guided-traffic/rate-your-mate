import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { WebSocketService } from './websocket.service';
import { AuthService } from './auth.service';
import { ConnectionStatusService } from './connection-status.service';

class FakeWebSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;
  static instances: FakeWebSocket[] = [];

  readyState = FakeWebSocket.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: ((ev: CloseEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  close = vi.fn((code?: number, reason?: string) => {
    this.readyState = FakeWebSocket.CLOSED;
  });

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  open(): void {
    this.readyState = FakeWebSocket.OPEN;
    this.onopen?.(new Event('open'));
  }

  receive(data: unknown): void {
    this.onmessage?.({ data: typeof data === 'string' ? data : JSON.stringify(data) } as MessageEvent);
  }

  serverClose(code: number, reason = ''): void {
    this.readyState = FakeWebSocket.CLOSED;
    this.onclose?.({ code, reason } as CloseEvent);
  }
}

describe('WebSocketService', () => {
  let service: WebSocketService;
  let token: string | null;
  let authenticated: boolean;
  let setDisconnected: ReturnType<typeof vi.fn>;

  const latest = () => FakeWebSocket.instances[FakeWebSocket.instances.length - 1];

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal('WebSocket', FakeWebSocket);
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'warn').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    token = 'header.payload.sig';
    authenticated = true;
    setDisconnected = vi.fn();

    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: AuthService, useValue: { getToken: () => token, isAuthenticated: () => authenticated } },
        { provide: ConnectionStatusService, useValue: { setDisconnected } },
      ],
    });
    service = TestBed.inject(WebSocketService);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  describe('connect', () => {
    it('does nothing without a token', () => {
      token = null;
      service.connect();
      expect(FakeWebSocket.instances).toHaveLength(0);
    });

    it('opens the socket with the token as query parameter', () => {
      service.connect();

      expect(latest().url).toBe('ws://localhost:8080/api/v1/ws?token=header.payload.sig');
      expect(service.isConnected()).toBe(false);
      latest().open();
      expect(service.isConnected()).toBe(true);
    });

    it('does not open a second socket while connecting or open', () => {
      service.connect();
      service.connect();
      expect(FakeWebSocket.instances).toHaveLength(1);

      latest().open();
      service.connect();
      expect(FakeWebSocket.instances).toHaveLength(1);
    });

    it('replaces a socket that is already closing', () => {
      service.connect();
      latest().readyState = FakeWebSocket.CLOSING;

      service.connect();
      expect(FakeWebSocket.instances).toHaveLength(2);
    });

    it('opens a new socket after the previous one closed', () => {
      service.connect();
      latest().open();
      latest().serverClose(1006);

      service.connect();
      expect(FakeWebSocket.instances).toHaveLength(2);
    });
  });

  describe('close handling', () => {
    it('reports a lost connection after it had been open', () => {
      service.connect();
      latest().open();
      latest().serverClose(1006, 'abnormal');

      expect(service.isConnected()).toBe(false);
      expect(setDisconnected).toHaveBeenCalledTimes(1);
    });

    it('does not report a failed initial connection', () => {
      service.connect();
      latest().serverClose(1006);

      expect(setDisconnected).not.toHaveBeenCalled();
    });

    it('does not report a normal close (1000)', () => {
      service.connect();
      latest().open();
      latest().serverClose(1000);

      expect(setDisconnected).not.toHaveBeenCalled();
    });

    it('does not report when the user is no longer authenticated', () => {
      service.connect();
      latest().open();
      authenticated = false;
      latest().serverClose(1006);

      expect(setDisconnected).not.toHaveBeenCalled();
    });
  });

  it('disconnect closes the socket with 1000 "User logout"', () => {
    service.connect();
    const socket = latest();
    socket.open();

    service.disconnect();

    expect(socket.close).toHaveBeenCalledWith(1000, 'User logout');
    expect(service.isConnected()).toBe(false);
    // A later connect must create a fresh socket.
    service.connect();
    expect(FakeWebSocket.instances).toHaveLength(2);
  });

  it('disconnect without a socket is a no-op', () => {
    expect(() => service.disconnect()).not.toThrow();
  });

  describe('message routing', () => {
    beforeEach(() => {
      service.connect();
      latest().open();
    });

    it.each([
      ['new_vote', 'newVote$'],
      ['settings_update', 'settingsUpdate$'],
      ['credits_reset', 'creditsReset$'],
      ['credits_given', 'creditsGiven$'],
      ['chat_message', 'chatMessage$'],
      ['new_king', 'newKing$'],
      ['games_sync_progress', 'gamesSyncProgress$'],
      ['games_sync_complete', 'gamesSyncComplete$'],
      ['games_highlight', 'gamesHighlight$'],
      ['vote_invalidation', 'voteInvalidation$'],
    ] as const)('routes "%s" to %s only', (type, subject) => {
      const subjects = [
        'newVote$', 'settingsUpdate$', 'creditsReset$', 'creditsGiven$', 'chatMessage$',
        'newKing$', 'gamesSyncProgress$', 'gamesSyncComplete$', 'voteInvalidation$', 'voteReceived$',
      ] as const;
      const received: Record<string, unknown[]> = {};
      subjects.forEach(s => {
        received[s] = [];
        (service[s] as import('rxjs').Subject<unknown>).subscribe(p => received[s].push(p));
      });

      const payload = { marker: type };
      latest().receive({ type, payload });

      subjects.forEach(s => expect(received[s]).toEqual(s === subject ? [payload] : []));
    });

    it('also publishes new votes on messages$', () => {
      const messages: unknown[] = [];
      service.messages$.subscribe(m => messages.push(m));

      latest().receive({ type: 'new_vote', payload: { vote_id: 5 } });
      latest().receive({ type: 'chat_message', payload: { id: 1 } });

      expect(messages).toEqual([{ type: 'new_vote', payload: { vote_id: 5 } }]);
    });

    it('survives malformed and unknown messages', () => {
      const votes: unknown[] = [];
      service.newVote$.subscribe(v => votes.push(v));

      expect(() => latest().receive('{not json')).not.toThrow();
      expect(() => latest().receive({ type: 'user_joined', payload: {} })).not.toThrow();
      latest().receive({ type: 'new_vote', payload: { vote_id: 1 } });

      expect(votes).toEqual([{ vote_id: 1 }]);
    });
  });
});
