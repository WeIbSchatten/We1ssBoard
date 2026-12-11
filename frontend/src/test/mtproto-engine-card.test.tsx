import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import EngineCard from '@/pages/tg-web-proxy/EngineCard';
import { HttpUtil, Msg } from '@/utils';

import { renderWithProviders } from './test-utils';

const LEGACY = {
  engine: 'legacy',
  telemtAvailable: true,
  telemtError: '',
  telemtVersion: '3.5.17',
  lastBackup: '',
};

afterEach(() => vi.restoreAllMocks());

describe('EngineCard', () => {
  // A host where telemt cannot run must not offer a switch that would only fail.
  it('disables the switch and shows why when telemt cannot run', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(
      new Msg(true, '', {
        ...LEGACY,
        telemtAvailable: false,
        telemtError: 'telemt runs only on Linux amd64 or arm64',
        telemtVersion: '',
      }),
    );
    renderWithProviders(<EngineCard />);
    expect(await screen.findByText(/telemt runs only on Linux amd64 or arm64/)).toBeTruthy();
    const button = screen.getByRole('button', { name: 'Switch to telemt' }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
  });

  it('warns about the backup, switches, and shows where the backup went', async () => {
    let server = LEGACY;
    vi.spyOn(HttpUtil, 'get').mockImplementation(async () => new Msg(true, '', server));
    const post = vi.spyOn(HttpUtil, 'post').mockImplementation(async () => {
      server = {
        ...LEGACY,
        engine: 'telemt',
        lastBackup: '/etc/we1ssboard/backups/telemt-switch-20261211-120000.db',
      };
      return new Msg(true, '', server);
    });
    renderWithProviders(<EngineCard />);
    fireEvent.click(await screen.findByRole('button', { name: 'Switch to telemt' }));
    expect(await screen.findByText(/backs up its database first/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(post.mock.calls[0][0]).toBe('/panel/api/mtprotoEngine/switch');
    expect(post.mock.calls[0][1]).toEqual({ engine: 'telemt' });
    expect(await screen.findByText(/telemt-switch-20261211-120000\.db/)).toBeTruthy();
  });
});
