import { Component, inject, ChangeDetectionStrategy } from '@angular/core';
import { Router, ActivatedRoute } from '@angular/router';

@Component({
  selector: 'app-auth-callback',
  standalone: true,
  template: `
    <div class="callback-page">
      <div class="callback-container">
        <div class="error-state">
          <span class="error-icon">❌</span>
          <h2>Anmeldung fehlgeschlagen</h2>
          <p>{{ error }}</p>
          <button class="btn btn-primary" (click)="goToLogin()">Zurück zum Login</button>
        </div>
      </div>
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.Eager,
  styles: [`
    @use 'variables' as *;

    .callback-page {
      min-height: 100vh;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 24px;
      background: $bg-primary;
    }

    .callback-container {
      text-align: center;
    }

    .error-state {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 16px;

      h2 {
        font-size: 24px;
        margin: 0;
      }

      p {
        color: $text-secondary;
        margin: 0;
      }
    }

    .error-icon {
      font-size: 48px;
    }
  `]
})
export class AuthCallbackComponent {
  private router = inject(Router);

  // A login with a token never gets here, see authCallbackGuard
  readonly error: string = inject(ActivatedRoute).snapshot.queryParams['error']
    || 'Kein Token erhalten. Bitte versuche es erneut.';

  goToLogin(): void {
    this.router.navigate(['/login']);
  }
}
