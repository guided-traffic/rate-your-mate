import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, provideRouter, Router, RouterStateSnapshot } from '@angular/router';
import { adminGuard } from './admin.guard';
import { AuthService } from '../services/auth.service';
import { CurrentUser } from '../models/user.model';
import { makeCurrentUser } from '../../testing/fixtures';

describe('adminGuard', () => {
  const user = signal<CurrentUser | null>(null);
  let navigate: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: AuthService, useValue: { user } }],
    });
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
  });

  afterEach(() => vi.restoreAllMocks());

  const run = () =>
    TestBed.runInInjectionContext(() => adminGuard({} as ActivatedRouteSnapshot, {} as RouterStateSnapshot));

  it('allows admins', () => {
    user.set(makeCurrentUser({ is_admin: true }));
    expect(run()).toBe(true);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('redirects non-admins to /timeline', () => {
    user.set(makeCurrentUser({ is_admin: false }));
    expect(run()).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/timeline']);
  });

  it('redirects while the user is not loaded yet', () => {
    user.set(null);
    expect(run()).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/timeline']);
  });
});
