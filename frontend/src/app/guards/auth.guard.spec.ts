import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, provideRouter, Router, RouterStateSnapshot } from '@angular/router';
import { authGuard } from './auth.guard';
import { AuthService } from '../services/auth.service';

describe('authGuard', () => {
  let token: string | null;
  let navigate: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    vi.spyOn(console, 'log').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: AuthService, useValue: { getToken: () => token } },
      ],
    });
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
  });

  afterEach(() => vi.restoreAllMocks());

  const run = () =>
    TestBed.runInInjectionContext(() => authGuard({} as ActivatedRouteSnapshot, {} as RouterStateSnapshot));

  it('allows navigation when AuthService returns a (non-expired) token', () => {
    token = 'header.payload.sig';
    expect(run()).toBe(true);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('blocks navigation and redirects to /login without a token', () => {
    token = null;
    expect(run()).toBe(false);
    expect(navigate).toHaveBeenCalledWith(['/login']);
  });
});
