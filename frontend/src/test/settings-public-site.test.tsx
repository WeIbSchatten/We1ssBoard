import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

import SettingsPage from '@/pages/settings/SettingsPage';
import { HttpUtil, Msg } from '@/utils';

import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());

describe('Public site in panel settings', () => {
  // The decoy serves both engines, so it is managed with the panel, not on the web-proxy page.
  it('loads and edits the public site from its Settings section', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) =>
      url.endsWith('/tgWebProxy/publicSite')
        ? new Msg(true, '', {
            dir: '/srv/tproxy-site',
            active: true,
            indexHtml: '<html></html>',
            assets: [],
            presets: [],
          })
        : new Msg(true, '', {}),
    );
    vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', {}));
    renderWithProviders(
      <MemoryRouter>
        <SettingsPage section="public-site" />
      </MemoryRouter>,
    );
    expect(await screen.findByRole('button', { name: 'Save & activate' })).toBeTruthy();
    expect(
      get.mock.calls.some(([u]) => String(u).endsWith('/panel/api/tgWebProxy/publicSite')),
    ).toBe(true);
  });
});
