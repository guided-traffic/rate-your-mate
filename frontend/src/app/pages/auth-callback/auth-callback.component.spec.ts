import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, provideRouter, Router } from '@angular/router';
import { AuthCallbackComponent } from './auth-callback.component';

describe('AuthCallbackComponent', () => {
  let navigate: ReturnType<typeof vi.spyOn>;

  function render(queryParams: Record<string, string>): HTMLElement {
    TestBed.configureTestingModule({
      imports: [AuthCallbackComponent],
      providers: [
        provideRouter([]),
        { provide: ActivatedRoute, useValue: { snapshot: { queryParams } } },
      ],
    });
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const fixture = TestBed.createComponent(AuthCallbackComponent);
    fixture.detectChanges();
    return fixture.nativeElement;
  }

  afterEach(() => vi.restoreAllMocks());

  it('shows the error from the backend', () => {
    const el = render({ error: 'Steam-Anmeldung abgelehnt', token: 'ignored' });
    expect(el.querySelector('.error-state p')!.textContent).toBe('Steam-Anmeldung abgelehnt');
    expect(navigate).not.toHaveBeenCalled();
  });

  it('shows an error when no token arrived and offers the way back to login', () => {
    const el = render({});

    expect(el.querySelector('.error-state p')!.textContent).toBe('Kein Token erhalten. Bitte versuche es erneut.');
    el.querySelector<HTMLButtonElement>('.error-state button')!.click();
    expect(navigate).toHaveBeenCalledWith(['/login']);
  });
});
