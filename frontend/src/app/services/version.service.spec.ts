import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { VersionService } from './version.service';
import { API } from '../../testing/fixtures';

describe('VersionService', () => {
  let service: VersionService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(VersionService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('shows the frontend version from the environment and a placeholder for the backend', () => {
    expect(service.frontendVersion()).toBe('dev');
    expect(service.backendVersion()).toBe('...');
    http.expectOne(`${API}/health`);
  });

  it('maps the health response into the backend signals', () => {
    http.expectOne(`${API}/health`).flush({
      status: 'ok', version: '1.4.0', buildTime: '2026-11-30T10:00:00Z', gitCommit: 'ce4982e',
    });

    expect(service.backendVersion()).toBe('1.4.0');
    expect(service.backendBuildTime()).toBe('2026-11-30T10:00:00Z');
    expect(service.backendGitCommit()).toBe('ce4982e');
  });

  it('falls back to "unknown" and empty strings for missing fields', () => {
    http.expectOne(`${API}/health`).flush({ status: 'ok' });

    expect(service.backendVersion()).toBe('unknown');
    expect(service.backendBuildTime()).toBe('');
    expect(service.backendGitCommit()).toBe('');
  });

  it('shows "offline" when the health request fails and recovers on refresh', () => {
    http.expectOne(`${API}/health`).error(new ProgressEvent('error'));
    expect(service.backendVersion()).toBe('offline');

    service.refresh();
    http.expectOne(`${API}/health`).flush({ status: 'ok', version: '1.5.0' });
    expect(service.backendVersion()).toBe('1.5.0');
  });
});
