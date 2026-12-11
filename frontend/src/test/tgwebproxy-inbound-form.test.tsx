import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';

import InboundFormModal from '@/pages/inbounds/form/InboundFormModal';
import { DBInbound } from '@/models/dbinbound';
import { HttpUtil, Msg } from '@/utils';
import { Protocols } from '@/schemas/primitives';

import { renderWithProviders } from './test-utils';

function mockServer(engine: 'telemt' | 'legacy') {
  vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) => {
    if (url.endsWith('/mtprotoEngine/status'))
      return new Msg(true, '', {
        engine,
        telemtAvailable: true,
        telemtError: '',
        telemtVersion: '3.5.17',
        lastBackup: '',
      });
    if (url.endsWith('/tgWebProxy/config'))
      return new Msg(true, '', {
        config: {},
        configExists: true,
        profilesExists: true,
        profiles: [
          {
            name: 'default',
            secret: '000102030405060708090a0b0c0d0e0f',
            backend: '127.0.0.1:2398',
          },
          {
            name: 'fb:alice',
            secret: '101112131415161718191a1b1c1d1e1f',
            backend: '127.0.0.1:2398',
          },
        ],
      });
    if (url.includes('/panel/api/inbounds/options')) return new Msg(true, '', []);
    return new Msg(true, '', {});
  });
}

function renderAdd(dbInbounds: DBInbound[] = []) {
  return renderWithProviders(
    <InboundFormModal
      open
      mode="add"
      dbInbound={null}
      dbInbounds={dbInbounds}
      availableNodes={[]}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
}

// Step from the current protocol to where tgwebproxy sits in Protocols; without it the list is shorter and wraps.
async function stepToTgWebProxy(): Promise<string> {
  const input = document.getElementById('protocol') as HTMLElement;
  const select = input.closest('.ant-select') as HTMLElement;
  const order = Object.values(Protocols) as string[];
  const steps = order.indexOf('tgwebproxy') - order.indexOf((select.textContent ?? '').trim());
  fireEvent.mouseDown(select.querySelector('.ant-select-selector') ?? select);
  for (let i = 0; i < steps; i++) fireEvent.keyDown(input, { key: 'ArrowDown', keyCode: 40 });
  fireEvent.keyDown(input, { key: 'Enter', keyCode: 13 });
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
  return (select.textContent ?? '').trim();
}

const existing = new DBInbound({
  id: 9,
  port: 443,
  listen: '',
  protocol: 'tgwebproxy',
  remark: 'web',
  enable: true,
  settings: { clients: [] },
  streamSettings: {},
  sniffing: {},
  nodeId: null,
});

async function engineLoaded() {
  await waitFor(() =>
    expect(
      vi.mocked(HttpUtil.get).mock.calls.some(([u]) => String(u).endsWith('/mtprotoEngine/status')),
    ).toBe(true),
  );
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

afterEach(() => vi.restoreAllMocks());

describe('TG Web Proxy inbound form', () => {
  it('offers the type only on telemt and only while none exists', async () => {
    mockServer('legacy');
    const legacy = renderAdd();
    await engineLoaded();
    expect(await stepToTgWebProxy()).not.toBe('tgwebproxy');
    legacy.unmount();

    mockServer('telemt');
    const taken = renderAdd([existing]);
    await engineLoaded();
    expect(await stepToTgWebProxy()).not.toBe('tgwebproxy');
    taken.unmount();

    mockServer('telemt');
    renderAdd();
    await engineLoaded();
    expect(await stepToTgWebProxy()).toBe('tgwebproxy');
  });

  it('fixes the port at 443 and saves the web-proxy settings', async () => {
    mockServer('telemt');
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', {}));
    renderAdd();
    await engineLoaded();
    expect(await stepToTgWebProxy()).toBe('tgwebproxy');
    const port = screen.getByLabelText('Port') as HTMLInputElement;
    expect(port.value).toBe('443');
    expect(port.disabled).toBe(true);

    fireEvent.click(screen.getByRole('tab', { name: 'Protocol' }));
    fireEvent.change(await screen.findByLabelText('Public hostname'), {
      target: { value: 'proxy.example.com' },
    });
    fireEvent.change(screen.getByLabelText('Public IP'), { target: { value: '203.0.113.5' } });
    fireEvent.change(screen.getByLabelText('Certificate file (fullchain)'), {
      target: { value: '/c.pem' },
    });
    fireEvent.change(screen.getByLabelText('Private key file'), { target: { value: '/k.pem' } });
    fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);

    const isAdd = ([url]: unknown[]) => url === '/panel/api/inbounds/add';
    await waitFor(() => expect(post.mock.calls.some(isAdd)).toBe(true));
    const payload = post.mock.calls.find(isAdd)![1] as {
      protocol: string;
      port: number;
      settings: string;
      sniffing: string;
    };
    expect(payload.protocol).toBe('tgwebproxy');
    expect(payload.port).toBe(443);
    expect(payload.sniffing).toBe('');
    expect(JSON.parse(payload.settings)).toMatchObject({
      hostname: 'proxy.example.com',
      publicIp: '203.0.113.5',
      certFile: '/c.pem',
      keyFile: '/k.pem',
      carrier: 'https',
      clients: [],
    });
  });
});
