import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { FooterComponent } from './footer';
import { LatencyService } from '../../services/latency.service';
import { API } from '../../../testing/fixtures';

describe('FooterComponent', () => {
  let http: HttpTestingController;

  beforeEach(() => {
    localStorage.clear();
    TestBed.configureTestingModule({
      imports: [FooterComponent],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  function render() {
    const fixture = TestBed.createComponent(FooterComponent);
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  const values = (el: HTMLElement) => Array.from(el.querySelectorAll('.version-value')).map(v => v.textContent);

  it('shows frontend and backend versions with the commit in the tooltip', () => {
    const { fixture, el } = render();
    http.expectOne(`${API}/health`).flush({ status: 'ok', version: '2.1.0', gitCommit: 'abc1234', buildTime: '' });
    fixture.detectChanges();

    expect(values(el)).toEqual(['dev', '2.1.0']);
    expect(el.querySelectorAll<HTMLElement>('.version-badge')[1].title).toBe('Backend Version (abc1234)');
    expect(el.querySelector('.version-value.offline')).toBeNull();
  });

  it('marks the backend as offline when the health check fails', () => {
    const { fixture, el } = render();
    http.expectOne(`${API}/health`).error(new ProgressEvent('error'));
    fixture.detectChanges();

    expect(el.querySelector('.version-value.offline')!.textContent).toBe('offline');
    expect(el.querySelectorAll<HTMLElement>('.version-badge')[1].title).toBe('Backend Version');
  });

  it('shows the WebSocket state and the average latency', () => {
    const { fixture, el } = render();
    http.expectOne(`${API}/health`).flush({ status: 'ok', version: '1' });
    expect(el.querySelector('.latency')!.textContent).toBe('...');
    expect(el.querySelector<HTMLElement>('.ws-dot')!.title).toBe('WebSocket getrennt');

    TestBed.inject(LatencyService).recordLatency(80);
    TestBed.inject(LatencyService).recordLatency(120);
    fixture.detectChanges();

    expect(el.querySelector('.latency')!.textContent).toBe('100ms');
  });
});
