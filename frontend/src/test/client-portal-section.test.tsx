import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import ClientPortalSection from '@/pages/clients/ClientPortalSection';
import { ClipboardManager, HttpUtil, Msg } from '@/utils';

import { renderWithProviders } from './test-utils';

function mockHttp(
  access: Record<string, unknown>,
  issued = { password: 'k7QmN2pXa9Rz', sentToTelegram: true },
) {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(
    new Msg(true, '', {
      status: 'own',
      hiddenKeys: 2,
      devices: 1,
      portalEnabled: true,
      directory: false,
      restricted: false,
      twoFactor: '',
      portalUrl: 'https://vpn.example.com/portal',
      ...access,
    }),
  );
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', issued));
  return { get, post };
}

afterEach(() => vi.restoreAllMocks());

describe('ClientPortalSection', () => {
  it('shows the access status, hidden keys and devices', async () => {
    mockHttp({});
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(await screen.findByText('Own password')).toBeTruthy();
    const rowValue = (label: string) =>
      screen.getByText(label).closest('tr')?.querySelector('.ant-descriptions-item-content')
        ?.textContent;
    expect(rowValue('Hidden keys')).toBe('2');
    expect(rowValue('Signed-in devices')).toBe('1');
  });

  it('asks before issuing, then shows the password once with the Telegram note', async () => {
    const { post } = mockHttp({});
    renderWithProviders(<ClientPortalSection email="alice" />);
    fireEvent.click(await screen.findByRole('button', { name: /Issue temporary password/ }));
    expect(post).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
    await waitFor(() =>
      expect(post.mock.calls[0]?.[0]).toBe('/panel/api/clients/portalPassword/alice'),
    );
    expect(await screen.findByText('k7QmN2pXa9Rz')).toBeTruthy();
    expect(screen.getByText('Also sent to the client in Telegram.')).toBeTruthy();
  });

  it('shows the portal address and copies a ready message for the client', async () => {
    mockHttp({});
    const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(await screen.findByText('https://vpn.example.com/portal')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Issue temporary password/ }));
    fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
    fireEvent.click(await screen.findByRole('button', { name: /Copy for the client/ }));
    await waitFor(() =>
      expect(copy).toHaveBeenCalledWith(
        'Client portal: https://vpn.example.com/portal\nLogin: alice\nTemporary password: k7QmN2pXa9Rz',
      ),
    );
  });

  it('explains a restricted directory client and clears the mark after confirmation', async () => {
    const { post } = mockHttp({ directory: true, restricted: true });
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(await screen.findByText('From the directory')).toBeTruthy();
    expect(screen.getByText(/subscription link does not work/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Remove the mark' }));
    expect(post).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
    await waitFor(() =>
      expect(post.mock.calls[0]?.[0]).toBe('/panel/api/clients/directoryClear/alice'),
    );
  });

  it('shows no directory mark for an ordinary client', async () => {
    mockHttp({});
    renderWithProviders(<ClientPortalSection email="alice" />);
    await screen.findByText('Own password');
    expect(screen.queryByText('From the directory')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Remove the mark' })).toBeNull();
  });

  it('resets the second factor after confirmation', async () => {
    const { post } = mockHttp({ twoFactor: 'totp' });
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(await screen.findByText('Authenticator app')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Reset the second factor' }));
    expect(post).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
    await waitFor(() =>
      expect(post.mock.calls[0]?.[0]).toBe('/panel/api/clients/portal2faReset/alice'),
    );
  });

  it('offers no reset while the second factor is off', async () => {
    mockHttp({});
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(await screen.findByText('Second factor')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Reset the second factor' })).toBeNull();
  });

  it('asks to save a new client first', () => {
    const { get } = mockHttp({});
    renderWithProviders(<ClientPortalSection />);
    expect(screen.getByText('Save the client first to manage portal access.')).toBeTruthy();
    expect(get).not.toHaveBeenCalled();
  });

  it('warns when the portal is off and offers no actions', async () => {
    mockHttp({ portalEnabled: false });
    renderWithProviders(<ClientPortalSection email="alice" />);
    expect(
      await screen.findByText('The client portal is off. Turn it on in Subscription settings.'),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Issue temporary password/ })).toBeNull();
  });
});
