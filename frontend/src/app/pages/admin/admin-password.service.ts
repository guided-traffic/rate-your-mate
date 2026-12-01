import { Injectable } from '@angular/core';
import { HttpHeaders } from '@angular/common/http';

/** Header the backend checks on admin requests when ADMIN_PASSWORD is set. */
export const ADMIN_PASSWORD_HEADER = 'X-Admin-Password';

/**
 * Holds the admin password entered in the admin page's password gate and adds
 * it to admin API requests. The password lives in memory only: it is never
 * written to storage, so a reload asks for it again.
 */
@Injectable({ providedIn: 'root' })
export class AdminPasswordService {
  private password: string | null = null;

  set(password: string): void {
    this.password = password;
  }

  clear(): void {
    this.password = null;
  }

  /** Request options carrying the password; empty when none was entered. */
  options(): { headers?: HttpHeaders } {
    return this.password ? { headers: new HttpHeaders({ [ADMIN_PASSWORD_HEADER]: this.password }) } : {};
  }
}
