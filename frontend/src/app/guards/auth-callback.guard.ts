import { inject } from '@angular/core';
import { CanActivateFn, RedirectCommand, Router } from '@angular/router';
import { AuthService } from '../services/auth.service';

/**
 * Takes the token from the Steam login redirect and goes straight to the games.
 * The callback page itself is only shown when the login failed. The callback URL
 * is replaced, so the token does not stay in the browser history.
 */
export const authCallbackGuard: CanActivateFn = route => {
  const { error, token } = route.queryParams;
  if (error || !token) {
    return true;
  }
  inject(AuthService).handleCallback(token);
  return new RedirectCommand(inject(Router).parseUrl('/games'), { replaceUrl: true });
};
