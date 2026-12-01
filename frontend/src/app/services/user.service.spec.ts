import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { UserService } from './user.service';
import { API, makeUser } from '../../testing/fixtures';
import { User } from '../models/user.model';

describe('UserService', () => {
  let service: UserService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(UserService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('getAll unwraps the users array from GET /users', () => {
    const users = [makeUser({ id: 2 }), makeUser({ id: 3 })];
    let result: User[] | undefined;

    service.getAll().subscribe(u => (result = u));
    const req = http.expectOne(`${API}/users`);
    expect(req.request.method).toBe('GET');
    req.flush({ users });

    expect(result).toEqual(users);
  });

  it('getOthers requests GET /users/others', () => {
    let result: User[] | undefined;

    service.getOthers().subscribe(u => (result = u));
    const req = http.expectOne(`${API}/users/others`);
    expect(req.request.method).toBe('GET');
    req.flush({ users: [makeUser({ id: 4 })] });

    expect(result?.map(u => u.id)).toEqual([4]);
  });

  it('getById unwraps the user from GET /users/:id', () => {
    let result: User | undefined;

    service.getById(42).subscribe(u => (result = u));
    http.expectOne(`${API}/users/42`).flush({ user: makeUser({ id: 42, username: 'answer' }) });

    expect(result?.username).toBe('answer');
  });
});
