import { Injectable, signal, computed, inject, OnDestroy } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { environment } from '../../environments/environment';

export type ConnectionState = 'loading' | 'connected' | 'disconnected' | 'reconnecting';

@Injectable({
  providedIn: 'root'
})
export class ConnectionStatusService implements OnDestroy {
  private http = inject(HttpClient);

  private state = signal<ConnectionState>('loading');
  private initialLoadComplete = signal(false);
  private reconnectAttempt = signal(0);
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private isCheckingHealth = false;
  private readonly reconnectBaseDelay = 2000;
  private readonly maxReconnectDelay = 10000;

  readonly isDisconnected = computed(() => this.state() === 'disconnected' || this.state() === 'reconnecting');
  readonly currentReconnectAttempt = this.reconnectAttempt.asReadonly();

  /**
   * True once the backoff has reached its cap (from attempt 5, about 16 s into the outage).
   * Reconnecting continues regardless; this only lets the UI offer a manual reload.
   */
  readonly showReloadAction = computed(() =>
    this.isDisconnected() && this.delayFor(this.reconnectAttempt()) >= this.maxReconnectDelay
  );

  ngOnDestroy(): void {
    this.clearReconnectTimer();
  }

  setConnected(): void {
    this.clearReconnectTimer();
    this.state.set('connected');
    this.reconnectAttempt.set(0);
  }

  setDisconnected(): void {
    if (this.state() !== 'disconnected' && this.state() !== 'reconnecting') {
      this.state.set('disconnected');
      this.startReconnect();
    }
  }

  markInitialLoadComplete(): void {
    this.initialLoadComplete.set(true);
    if (this.state() === 'loading') {
      this.state.set('connected');
    }
  }

  private startReconnect(): void {
    // Don't start another reconnect if already in progress
    if (this.reconnectTimer || this.isCheckingHealth) {
      console.log('[ConnectionStatus] Reconnect already in progress, skipping');
      return;
    }

    this.attemptReconnect();
  }

  private attemptReconnect(): void {
    // Double-check we're not already reconnecting
    if (this.reconnectTimer || this.isCheckingHealth) {
      return;
    }

    // No attempt limit: giving up would leave the overlay up with nothing left to recover it.
    const attempt = this.reconnectAttempt() + 1;

    this.state.set('reconnecting');
    this.reconnectAttempt.set(attempt);

    const delay = this.delayFor(attempt);
    console.log(`[ConnectionStatus] Reconnect attempt ${attempt} in ${delay}ms`);

    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.checkBackendHealth();
    }, delay);
  }

  private checkBackendHealth(): void {
    // Prevent multiple health checks running simultaneously
    if (this.isCheckingHealth) {
      return;
    }

    this.isCheckingHealth = true;

    // Use the health check endpoint under /api/v1 for proper ingress routing
    this.http.get(`${environment.apiUrl}/health`, { responseType: 'text' }).subscribe({
      next: () => {
        console.log('[ConnectionStatus] Backend is back online');
        this.isCheckingHealth = false;
        this.setConnected();
        // Trigger a page reload to refresh all data
        this.reloadPage();
      },
      error: () => {
        console.log('[ConnectionStatus] Backend still unavailable');
        this.isCheckingHealth = false;
        this.attemptReconnect();
      }
    });
  }

  // Used after recovery and by the overlay's reload action. A separate method so tests can
  // replace it; jsdom does not allow stubbing location.reload.
  reloadPage(): void {
    window.location.reload();
  }

  // Exponential backoff (factor 1.5) capped at maxReconnectDelay.
  private delayFor(attempt: number): number {
    if (attempt < 1) {
      return 0;
    }
    return Math.min(this.reconnectBaseDelay * Math.pow(1.5, attempt - 1), this.maxReconnectDelay);
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }
}
