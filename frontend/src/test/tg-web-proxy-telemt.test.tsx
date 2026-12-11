import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';

import TgWebProxyPage from '@/pages/tg-web-proxy/TgWebProxyPage';
import { HttpUtil, Msg } from '@/utils';

import { renderWithProviders } from './test-utils';

const baseStatus = {
  supported: true,
  platform: 'linux/amd64',
  binaryInstalled: false,
  binaryPath: '/usr/local/bin/tproxy-server',
  configPath: '/etc/tproxy-server/config.json',
  profilesPath: '/etc/tproxy-server/profiles.json',
  configExists: false,
  profilesExists: false,
  profilesMode: '',
  profilesModeOk: false,
  profileCount: 0,
  hostname: '',
  basePath: '',
  configError: '',
  units: [],
  admin: {
    address: '',
    reachable: false,
    healthy: false,
    ready: false,
    readyDetail: '',
    error: '',
    metrics: {},
  },
  job: { kind: '', unit: '', state: 'idle', exitCode: null, startedAt: 0, log: '' },
  caddyEncode: { path: '', exists: false, needsFix: false },
  usesWebSocket: false,
  backends: { managed: [] },
};

function mockPage(status: unknown) {
  vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) => {
    if (url.endsWith('/tgWebProxy/status')) return new Msg(true, '', status);
    if (url.endsWith('/mtprotoEngine/status'))
      return new Msg(true, '', {
        engine: 'telemt',
        telemtAvailable: true,
        telemtError: '',
        telemtVersion: '3.5.17',
        lastBackup: '',
      });
    if (url.endsWith('/tgWebProxy/telemt'))
      return new Msg(true, '', {
        hostname: 'proxy.example.com',
        publicIp: '',
        certFile: '',
        keyFile: '',
        carrier: 'https',
        routeOutbound: '',
        socksPort: 0,
      });
    return new Msg(true, '', {
      config: {},
      configExists: true,
      profilesExists: true,
      profiles: [],
    });
  });
}

afterEach(() => vi.restoreAllMocks());

describe('TG Web Proxy page on telemt', () => {
  // telemt ships with the panel: offering to install tproxy-server there would undo the switch.
  it('shows the telemt settings and no install controls when telemt is active', async () => {
    mockPage({
      ...baseStatus,
      telemt: {
        active: true,
        running: false,
        error: '',
        hostname: 'proxy.example.com',
        port443Busy: true,
        noProfiles: false,
        lastLog: '',
      },
    });
    renderWithProviders(<TgWebProxyPage />);
    expect(await screen.findByRole('tab', { name: 'telemt settings' })).toBeTruthy();
    expect(screen.getByText(/Port 443 is already in use/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Install/ })).toBeNull();
  });

  // Without a profile telemt is not started; the page must say what to do rather than show it as broken.
  it('asks for a profile instead of reporting a stopped web-proxy', async () => {
    mockPage({
      ...baseStatus,
      telemt: {
        active: true,
        running: false,
        error: '',
        hostname: 'proxy.example.com',
        port443Busy: false,
        noProfiles: true,
        lastLog: '',
      },
    });
    renderWithProviders(<TgWebProxyPage />);
    expect(await screen.findByText(/Add a profile on the Profiles tab/)).toBeTruthy();
    expect(screen.queryByText('Stopped')).toBeNull();
  });

  it('keeps the legacy page when telemt is not active', async () => {
    mockPage(baseStatus);
    renderWithProviders(<TgWebProxyPage />);
    expect(await screen.findByRole('tab', { name: 'Overview' })).toBeTruthy();
    expect(screen.queryByRole('tab', { name: 'telemt settings' })).toBeNull();
  });
});
