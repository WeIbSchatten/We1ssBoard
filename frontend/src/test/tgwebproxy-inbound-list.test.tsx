import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { Table } from 'antd';

import { useInboundColumns } from '@/pages/inbounds/list/useInboundColumns';
import type { DBInboundRecord } from '@/pages/inbounds/list/types';
import { DBInbound } from '@/models/dbinbound';
import { HttpUtil, Msg } from '@/utils';

import { renderWithProviders } from './test-utils';

const webProxy = new DBInbound({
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
}) as unknown as DBInboundRecord;

function Harness() {
  const columns = useInboundColumns({
    hasAnyRemark: false,
    hasAnySubSortIndex: false,
    hasActiveNode: false,
    nodesById: new Map(),
    hostRemarksByInboundId: new Map(),
    clientCount: {},
    inboundSpeed: {},
    subEnable: false,
    expireDiff: 0,
    trafficDiff: 0,
    onRowAction: () => {},
    onSwitchEnable: () => {},
  });
  return <Table columns={columns} dataSource={[webProxy]} rowKey="id" pagination={false} />;
}

function mockEngine(engine: 'telemt' | 'legacy') {
  vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) =>
    url.endsWith('/mtprotoEngine/status')
      ? new Msg(true, '', {
          engine,
          telemtAvailable: true,
          telemtError: '',
          telemtVersion: '',
          lastBackup: '',
        })
      : new Msg(true, '', {}),
  );
}

afterEach(() => vi.restoreAllMocks());

describe('TG Web Proxy row in the inbound list', () => {
  // On mtg + tproxy-server nothing serves this inbound; switching it on would only mislead.
  it('is marked inert with its switch locked on the legacy engine', async () => {
    mockEngine('legacy');
    renderWithProviders(<Harness />);
    expect(await screen.findByText('works only on telemt')).toBeTruthy();
    expect((screen.getByRole('switch') as HTMLButtonElement).disabled).toBe(true);
  });

  it('behaves like any inbound on telemt', async () => {
    mockEngine('telemt');
    renderWithProviders(<Harness />);
    await vi.waitFor(() =>
      expect(
        vi
          .mocked(HttpUtil.get)
          .mock.calls.some(([u]) => String(u).endsWith('/mtprotoEngine/status')),
      ).toBe(true),
    );
    expect(screen.queryByText('works only on telemt')).toBeNull();
    expect((screen.getByRole('switch') as HTMLButtonElement).disabled).toBe(false);
  });
});
