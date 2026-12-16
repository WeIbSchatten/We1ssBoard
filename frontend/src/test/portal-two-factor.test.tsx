import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import PortalLogin from '@/pages/portal/PortalLogin';
import PortalTwoFactor from '@/pages/portal/PortalTwoFactor';
import type { PortalTwoFactorStatus } from '@/schemas/portal';

import { renderWithProviders } from './test-utils';

const CODES = ['aaaa-bbbb-cccc', 'dddd-eeee-ffff'];

type Answer = [status: number, body?: unknown, headers?: Record<string, string>];

/** Answers each portal path from its queue; the last answer repeats. */
function serve(answers: Record<string, Answer[]>) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
    const path = String(url).replace('/portal/api', '');
    const queue = answers[path];
    if (!queue) throw new Error(`unexpected request to ${path}`);
    const [status, body, headers] = queue.length > 1 ? queue.shift()! : queue[0];
    return new Response(body === undefined ? null : JSON.stringify(body), { status, headers });
  });
}

const sent = (mock: ReturnType<typeof serve>, path: string) =>
  mock.mock.calls
    .filter(([url]) => String(url) === `/portal/api${path}`)
    .map(([, init]) => (init?.body ? JSON.parse(String(init.body)) : undefined));

const held = (method: string, error = 'two_factor_required') => ({
  error,
  challenge: 'ch-1',
  method,
  emailHint: method === 'email' ? 'i•••@corp.example' : '',
});

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));
const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

async function login() {
  const onLoggedIn = vi.fn();
  renderWithProviders(<PortalLogin onLoggedIn={onLoggedIn} />);
  fill('Login', 'a.smirnova');
  fill('Password', 'secret-pass');
  click('Sign in');
  await screen.findByText('Confirm it is you');
  return onLoggedIn;
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the second step of a login', () => {
  it('lets the client in only after the code', async () => {
    const http = serve({
      '/login': [[403, held('totp')]],
      '/login/verify': [
        [400, { error: 'wrong_code' }],
        [200, { csrfToken: 'x' }],
      ],
    });
    const onLoggedIn = await login();
    expect(screen.getByText('Enter the code from your authenticator app.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Send/ })).toBeNull();
    fill('Code', '111111');
    click('Sign in');
    expect(await screen.findByText('Wrong code')).toBeTruthy();
    expect(onLoggedIn).not.toHaveBeenCalled();
    fill('Code', '222222');
    click('Sign in');
    await waitFor(() => expect(onLoggedIn).toHaveBeenCalled());
    expect(sent(http, '/login/verify')).toEqual([
      { challenge: 'ch-1', code: '111111' },
      { challenge: 'ch-1', code: '222222' },
    ]);
  });

  it('mails again only after the pause', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const http = serve({ '/login': [[403, held('email')]], '/login/resend': [[204]] });
    await login();
    expect(screen.getByText('We sent a code to i•••@corp.example.')).toBeTruthy();
    const again = () => screen.getByRole('button', { name: /Send again/ }) as HTMLButtonElement;
    expect(again().disabled).toBe(true);
    await vi.advanceTimersByTimeAsync(61_000);
    await waitFor(() => expect(again().disabled).toBe(false));
    fireEvent.click(again());
    await waitFor(() => expect(sent(http, '/login/resend')).toEqual([{ challenge: 'ch-1' }]));
    await waitFor(() => expect(again().disabled).toBe(true));
  });

  it('asks for a recovery code when the mail did not go out', async () => {
    const http = serve({
      '/login': [[503, held('email', 'email_unavailable')]],
      '/login/verify': [[200, {}]],
    });
    const onLoggedIn = await login();
    expect(screen.getByText(/The code could not be sent/)).toBeTruthy();
    click('Use the usual code');
    expect(screen.getByRole('button', { name: /Send again/ })).toBeTruthy();
    click('Use a recovery code');
    fill('Recovery code', CODES[0]);
    click('Sign in');
    await waitFor(() => expect(onLoggedIn).toHaveBeenCalled());
    expect(sent(http, '/login/verify')).toEqual([{ challenge: 'ch-1', code: CODES[0] }]);
  });

  it('returns to the password when the login expired', async () => {
    serve({
      '/login': [[403, held('totp')]],
      '/login/verify': [[400, { error: 'login_expired' }]],
    });
    await login();
    click('Use a recovery code');
    fill('Recovery code', CODES[0]);
    click('Sign in');
    expect(
      await screen.findByText('This sign-in has ended. Enter your password again.'),
    ).toBeTruthy();
    expect((screen.getByLabelText('Login') as HTMLInputElement).value).toBe('a.smirnova');
    expect((screen.getByLabelText('Password') as HTMLInputElement).value).toBe('');
  });
});

const OFF: PortalTwoFactorStatus = {
  method: '',
  available: ['totp', 'email'],
  byDirectory: false,
  emailHint: 'i•••@corp.example',
  recoveryLeft: 0,
};

function renderFactor(status: Partial<PortalTwoFactorStatus>, readOnly = false) {
  const onChanged = vi.fn();
  const onUnauthorized = vi.fn();
  renderWithProviders(
    <PortalTwoFactor
      status={{ ...OFF, ...status }}
      readOnly={readOnly}
      onChanged={onChanged}
      onUnauthorized={onUnauthorized}
    />,
  );
  return { onChanged, onUnauthorized };
}

describe('PortalTwoFactor', () => {
  it('turns the app on: password, key, code, then the recovery codes', async () => {
    const http = serve({
      '/2fa/setup': [
        [400, { error: 'wrong_password' }],
        [200, { secret: 'JBSWY3DP', otpauthUrl: 'otpauth://totp/x?secret=JBSWY3DP' }],
      ],
      '/2fa/enable': [[200, { recoveryCodes: CODES }]],
    });
    const { onChanged } = renderFactor({});
    click('Authenticator app');
    fill('Password', 'nope');
    click('Continue');
    expect(await screen.findByText('The current password is wrong')).toBeTruthy();
    fill('Password', 'secret-pass');
    click('Continue');
    expect(await screen.findByText('JBSWY3DP')).toBeTruthy();
    fill('Code', '123456');
    click('Turn on');
    expect(await screen.findByText(CODES[1])).toBeTruthy();
    expect(onChanged).toHaveBeenCalled();
    expect(sent(http, '/2fa/setup')[1]).toEqual({ method: 'totp', password: 'secret-pass' });
    click('I saved them');
    expect(screen.queryByText(CODES[1])).toBeNull();
  });

  it('turns off with a mailed code', async () => {
    const http = serve({ '/2fa/send': [[204]], '/2fa/disable': [[204]] });
    const { onChanged } = renderFactor({ method: 'email', recoveryLeft: 3 });
    expect(screen.getByText(/Recovery codes left: 3/)).toBeTruthy();
    click('Turn off');
    click('Send a code');
    await screen.findByRole('button', { name: /Send again \(\d+\)/ });
    fill('Code', '123456');
    fireEvent.click(await screen.findByRole('button', { name: /Turn off/ }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    expect(sent(http, '/2fa/disable')).toEqual([{ code: '123456' }]);
  });

  it('leaves the page when the session ended meanwhile', async () => {
    serve({ '/2fa/recovery': [[401, { error: 'unauthorized' }]] });
    const { onUnauthorized } = renderFactor({ method: 'totp', recoveryLeft: 10 });
    click('New recovery codes');
    fill('Code', '123456');
    click('New recovery codes');
    await waitFor(() => expect(onUnauthorized).toHaveBeenCalled());
  });

  it('offers nothing to turn on when the directory provides it', () => {
    renderFactor({ byDirectory: true });
    expect(screen.getByText('Your company directory provides the second factor.')).toBeTruthy();
    expect(screen.queryAllByRole('button')).toHaveLength(0);
  });

  it('shows the real state when another tab already turned it on', async () => {
    serve({
      '/2fa/setup': [[200, { secret: 'JBSWY3DP', otpauthUrl: 'otpauth://totp/x' }]],
      '/2fa/enable': [[409, { error: 'two_factor_on' }]],
    });
    const { onChanged } = renderFactor({});
    click('Authenticator app');
    fill('Password', 'secret-pass');
    click('Continue');
    fireEvent.change(await screen.findByLabelText('Code'), { target: { value: '123456' } });
    click('Turn on');
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    expect(screen.queryByLabelText('Code')).toBeNull();
  });

  it('lets a disabled client turn it off', () => {
    renderFactor({ method: 'totp' }, true);
    const off = screen.getByRole('button', { name: 'Turn off' }) as HTMLButtonElement;
    expect(off.disabled).toBe(false);
  });

  it('does not let a disabled client turn it on', () => {
    renderFactor({}, true);
    const on = screen.getByRole('button', { name: 'Authenticator app' }) as HTMLButtonElement;
    expect(on.disabled).toBe(true);
  });
});
