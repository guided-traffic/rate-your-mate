import { Component, computed, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { App } from './app';
import { HeaderComponent } from './components/header/header.component';
import { FooterComponent } from './components/footer/footer';
import { AuthService } from './services/auth.service';
import { WebSocketService } from './services/websocket.service';
import { ConnectionStatusService } from './services/connection-status.service';
import { AchievementService } from './services/achievement.service';
import { ChatService } from './services/chat.service';
import { CurrentUser } from './models/user.model';
import { API, makeAchievement, makeCurrentUser } from '../testing/fixtures';

@Component({ selector: 'app-header', template: '<div class="stub-header"></div>' })
class StubHeader {}

@Component({ selector: 'app-footer', template: '' })
class StubFooter {}

describe('App', () => {
  const tokenExists = signal(false);
  const user = signal<CurrentUser | null>(null);
  const isLoading = signal(false);
  const unreadCount = signal(0);
  let ws: { connect: ReturnType<typeof vi.fn>; disconnect: ReturnType<typeof vi.fn> };
  let markInitialLoadComplete: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    tokenExists.set(false);
    user.set(null);
    isLoading.set(false);
    unreadCount.set(0);
    ws = { connect: vi.fn(), disconnect: vi.fn() };

    TestBed.configureTestingModule({
      imports: [App],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: AuthService,
          useValue: {
            user,
            isLoading,
            isAuthenticated: computed(() => tokenExists() || !!user()),
          },
        },
        { provide: WebSocketService, useValue: ws },
        { provide: ChatService, useValue: { unreadCount } },
      ],
    });
    TestBed.overrideComponent(App, {
      remove: { imports: [HeaderComponent, FooterComponent] },
      add: { imports: [StubHeader, StubFooter] },
    });
    markInitialLoadComplete = vi.spyOn(TestBed.inject(ConnectionStatusService), 'markInitialLoadComplete');
  });

  afterEach(() => vi.restoreAllMocks());

  function render() {
    const fixture = TestBed.createComponent(App);
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  describe('when not authenticated', () => {
    it('renders no header and no chat button, and keeps the WebSocket closed', () => {
      const { el } = render();

      expect(el.querySelector('.stub-header')).toBeNull();
      expect(el.querySelector('.chat-fab')).toBeNull();
      expect(el.querySelector('main')!.classList).not.toContain('with-header');
      expect(ws.disconnect).toHaveBeenCalled();
      expect(ws.connect).not.toHaveBeenCalled();
      expect(markInitialLoadComplete).toHaveBeenCalled();
    });

    it('hides the loading overlay once the initial load is complete', () => {
      const { el } = render();
      expect(el.querySelector('app-loading-overlay .overlay')!.classList).toContain('hidden');
    });
  });

  describe('when authenticated', () => {
    it('waits for the user before connecting the WebSocket', () => {
      tokenExists.set(true);
      isLoading.set(true);
      const { fixture, el } = render();

      expect(el.querySelector('.stub-header')).not.toBeNull();
      expect(ws.connect).not.toHaveBeenCalled();
      expect(markInitialLoadComplete).not.toHaveBeenCalled();
      expect(el.querySelector('app-loading-overlay .overlay')!.classList).not.toContain('hidden');

      user.set(makeCurrentUser());
      isLoading.set(false);
      fixture.detectChanges();

      expect(ws.connect).toHaveBeenCalled();
      expect(markInitialLoadComplete).toHaveBeenCalled();
      expect(el.querySelector('app-loading-overlay .overlay')!.classList).toContain('hidden');
    });

    it('completes the initial load without connecting when loading the user failed', () => {
      tokenExists.set(true);
      isLoading.set(true);
      const { fixture } = render();

      isLoading.set(false);
      fixture.detectChanges();

      expect(markInitialLoadComplete).toHaveBeenCalled();
      expect(ws.connect).not.toHaveBeenCalled();
    });

    it('renders the header, offsets main and links the chat button to /chat', () => {
      tokenExists.set(true);
      user.set(makeCurrentUser());
      const { el } = render();

      expect(el.querySelector('.stub-header')).not.toBeNull();
      expect(el.querySelector('main')!.classList).toContain('with-header');
      expect(el.querySelector('a.chat-fab')!.getAttribute('href')).toBe('/chat');
    });

    it.each([
      [0, null],
      [1, '1'],
      [99, '99'],
      [100, '99+'],
      [250, '99+'],
    ])('shows %i unread messages as %s', (count, label) => {
      tokenExists.set(true);
      user.set(makeCurrentUser());
      unreadCount.set(count);
      const { el } = render();

      expect(el.querySelector('.chat-fab-badge')?.textContent?.trim() ?? null).toBe(label);
    });

    it('closes the WebSocket on logout', () => {
      tokenExists.set(true);
      user.set(makeCurrentUser());
      const { fixture, el } = render();
      ws.disconnect.mockClear();

      tokenExists.set(false);
      user.set(null);
      fixture.detectChanges();

      expect(ws.disconnect).toHaveBeenCalled();
      expect(el.querySelector('.chat-fab')).toBeNull();
    });
  });

  it('disconnects the WebSocket when destroyed', () => {
    tokenExists.set(true);
    user.set(makeCurrentUser());
    const { fixture } = render();
    ws.disconnect.mockClear();

    fixture.destroy();

    expect(ws.disconnect).toHaveBeenCalledTimes(1);
  });

  describe('achievement cache', () => {
    it('loads the achievements once at startup so chat tooltips have descriptions', () => {
      render();
      const http = TestBed.inject(HttpTestingController);

      const req = http.expectOne(`${API}/achievements`);
      expect(req.request.method).toBe('GET');
      req.flush({ achievements: [makeAchievement({ id: 'pro', description: 'Plays like a pro' })], positive: [], negative: [] });

      const achievements = TestBed.inject(AchievementService);
      expect(achievements.getDescription('pro')).toBe('Plays like a pro');
      // /rate asking again later must not trigger a second request.
      achievements.getAll().subscribe();
      http.expectNone(`${API}/achievements`);
    });
  });
});
