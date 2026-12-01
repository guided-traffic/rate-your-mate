import { computed, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { LoadingOverlayComponent } from './loading-overlay.component';
import { AuthService } from '../../services/auth.service';
import { ConnectionStatusService } from '../../services/connection-status.service';
import { CurrentUser } from '../../models/user.model';
import { makeCurrentUser } from '../../../testing/fixtures';

describe('LoadingOverlayComponent', () => {
  const tokenExists = signal(false);
  const user = signal<CurrentUser | null>(null);
  const disconnected = signal(false);
  const attempt = signal(0);
  const showReloadAction = signal(false);
  let reloadPage: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    tokenExists.set(false);
    user.set(null);
    disconnected.set(false);
    attempt.set(0);
    showReloadAction.set(false);
    reloadPage = vi.fn();
    TestBed.configureTestingModule({
      imports: [LoadingOverlayComponent],
      providers: [
        { provide: AuthService, useValue: { user, isAuthenticated: computed(() => tokenExists() || !!user()) } },
        { provide: ConnectionStatusService, useValue: { isDisconnected: disconnected, currentReconnectAttempt: attempt, showReloadAction, reloadPage } },
      ],
    });
  });

  function render(): { overlay: HTMLElement; message: string; reloadButton: HTMLButtonElement | null } {
    const fixture = TestBed.createComponent(LoadingOverlayComponent);
    fixture.detectChanges();
    const el: HTMLElement = fixture.nativeElement;
    return {
      overlay: el.querySelector('.overlay')!,
      message: el.querySelector('.message')!.textContent!,
      reloadButton: el.querySelector<HTMLButtonElement>('.reload-btn'),
    };
  }

  it('is hidden for anonymous visitors', () => {
    expect(render().overlay.classList).toContain('hidden');
  });

  it('shows "Loading..." while an authenticated user is being loaded', () => {
    tokenExists.set(true);
    const { overlay, message } = render();

    expect(overlay.classList).not.toContain('hidden');
    expect(message).toBe('Loading...');
  });

  it('is hidden once the user is loaded', () => {
    tokenExists.set(true);
    user.set(makeCurrentUser());
    expect(render().overlay.classList).toContain('hidden');
  });

  it('shows the reconnect attempt while the backend is unreachable', () => {
    user.set(makeCurrentUser());
    disconnected.set(true);
    attempt.set(3);
    const { overlay, message } = render();

    expect(overlay.classList).not.toContain('hidden');
    expect(message).toBe('Backend connection lost. Reconnecting... (Attempt 3)');
  });

  it('omits the attempt number before the first attempt', () => {
    disconnected.set(true);
    expect(render().message).toBe('Backend connection lost. Reconnecting...');
  });

  it('keeps counting attempts past the former limit of 10', () => {
    disconnected.set(true);
    attempt.set(27);
    expect(render().message).toBe('Backend connection lost. Reconnecting... (Attempt 27)');
  });

  it('offers no reload button during the first, quick attempts', () => {
    disconnected.set(true);
    attempt.set(2);
    expect(render().reloadButton).toBeNull();
  });

  it('offers a reload button once the service allows it and reloads on click', () => {
    disconnected.set(true);
    attempt.set(5);
    showReloadAction.set(true);
    const { reloadButton } = render();

    expect(reloadButton!.textContent!.trim()).toBe('Reload page');
    reloadButton!.click();
    expect(reloadPage).toHaveBeenCalledTimes(1);
  });
});
