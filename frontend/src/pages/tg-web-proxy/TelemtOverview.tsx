import { useTranslation } from 'react-i18next';
import { Alert, Card, Descriptions, Space, Tag, Typography } from 'antd';

import type { RelayTelemtStatus } from '@/generated/types';
import EngineCard from './EngineCard';

export default function TelemtOverview({ status }: { status: RelayTelemtStatus }) {
  const { t } = useTranslation();
  return (
    <Space direction="vertical" style={{ width: '100%' }}>
      <EngineCard />
      <Card size="small" title={t('pages.tgWebProxy.telemt.statusTitle')}>
        <Descriptions size="small" column={1}>
          <Descriptions.Item label={t('pages.tgWebProxy.telemt.hostname')}>
            {status.hostname || '—'}
          </Descriptions.Item>
          <Descriptions.Item label={t('pages.tgWebProxy.telemt.state')}>
            <Tag color={status.running ? 'green' : 'red'}>
              {status.running
                ? t('pages.tgWebProxy.telemt.running')
                : t('pages.tgWebProxy.telemt.stopped')}
            </Tag>
          </Descriptions.Item>
        </Descriptions>
        {status.port443Busy && (
          <Alert type="error" showIcon title={t('pages.tgWebProxy.telemt.portBusy')} />
        )}
        {status.error && !status.port443Busy && (
          <Alert type="error" showIcon title={status.error} />
        )}
        {status.lastLog && <Typography.Text code>{status.lastLog}</Typography.Text>}
      </Card>
    </Space>
  );
}
