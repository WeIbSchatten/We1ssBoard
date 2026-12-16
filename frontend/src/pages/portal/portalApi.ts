import {
  PortalFactorSetupSchema,
  PortalHeldLoginSchema,
  PortalProfileSchema,
  PortalRecoveryCodesSchema,
} from '@/schemas/portal';
import type {
  PortalFactorMethod,
  PortalFactorSetup,
  PortalHeldLogin,
  PortalProfile,
} from '@/schemas/portal';
import { LanguageManager } from '@/utils';

/** An API failure carrying the portal's error code, e.g. invalid_credentials or nothing_visible. */
export class PortalApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly retryAfter?: number;
  readonly body?: unknown;

  constructor(code: string, status: number, retryAfter?: number, body?: unknown) {
    super(code);
    this.name = 'PortalApiError';
    this.code = code;
    this.status = status;
    this.retryAfter = retryAfter;
    this.body = body;
  }
}

const base = () => `${window.__PORTAL__?.basePath ?? '/portal'}/api`;

// The cookie session pairs with a CSRF token that login, profile and must-change answers hand out.
let csrfToken = '';

async function call(method: string, path: string, body?: unknown): Promise<unknown> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    // The server writes its mails in the language chosen on the page, not in the browser's.
    'Accept-Language': LanguageManager.getLanguage('subscription'),
  };
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken;
  const res = await fetch(`${base()}${path}`, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data: unknown = res.status === 204 ? undefined : await res.json().catch(() => undefined);
  const token = (data as { csrfToken?: unknown } | undefined)?.csrfToken;
  if (typeof token === 'string' && token) csrfToken = token;
  if (!res.ok) {
    const code = (data as { error?: string } | undefined)?.error ?? 'internal';
    const retry = Number(res.headers.get('Retry-After'));
    throw new PortalApiError(
      code,
      res.status,
      Number.isFinite(retry) && retry > 0 ? retry : undefined,
      data,
    );
  }
  return data;
}

export const portalApi = {
  async login(login: string, password: string): Promise<{ held?: PortalHeldLogin }> {
    try {
      await call('POST', '/login', { login, password, client: 'web' });
      return {};
    } catch (err) {
      const held = PortalHeldLoginSchema.safeParse(err instanceof PortalApiError && err.body);
      if (held.success) return { held: held.data };
      throw err;
    }
  },
  async verifyLogin(challenge: string, code: string): Promise<void> {
    await call('POST', '/login/verify', { challenge, code });
  },
  async resendLoginCode(challenge: string): Promise<void> {
    await call('POST', '/login/resend', { challenge });
  },
  async setupFactor(method: PortalFactorMethod, password: string): Promise<PortalFactorSetup> {
    return PortalFactorSetupSchema.parse(await call('POST', '/2fa/setup', { method, password }));
  },
  async enableFactor(code: string): Promise<string[]> {
    const data = await call('POST', '/2fa/enable', { code });
    return PortalRecoveryCodesSchema.parse(data).recoveryCodes;
  },
  async newRecoveryCodes(code: string): Promise<string[]> {
    const data = await call('POST', '/2fa/recovery', { code });
    return PortalRecoveryCodesSchema.parse(data).recoveryCodes;
  },
  async disableFactor(code: string): Promise<void> {
    await call('POST', '/2fa/disable', { code });
  },
  async sendFactorCode(): Promise<void> {
    await call('POST', '/2fa/send');
  },
  async logout(): Promise<void> {
    await call('POST', '/logout');
    csrfToken = '';
  },
  async me(): Promise<PortalProfile> {
    return PortalProfileSchema.parse(await call('GET', '/me'));
  },
  async changePassword(current: string, next: string): Promise<void> {
    await call('POST', '/password', { current, new: next });
  },
  async replaceHidden(keys: { inboundId: number; hostId: number }[]): Promise<void> {
    await call('PUT', '/hidden', { keys });
  },
  async revokeDevice(id: number): Promise<void> {
    await call('DELETE', `/devices/${id}`);
  },
};
