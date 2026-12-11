import { useTranslation } from 'react-i18next';
import { Alert, Button, Card, Descriptions, Space, Tag, Typography } from 'antd';

import type { RelayTelemtStatus } from '@/generated/types';
import EngineCard from './EngineCard';

const basePath = window.X_UI_BASE_PATH || '';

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
            {status.noProfiles ? (
              <Tag>{t('pages.tgWebProxy.telemt.waiting')}</Tag>
            ) : (
              <Tag color={status.running ? 'green' : 'red'}>
                {status.running
                  ? t('pages.tgWebProxy.telemt.running')
                  : t('pages.tgWebProxy.telemt.stopped')}
              </Tag>
            )}
          </Descriptions.Item>
        </Descriptions>
        {status.noProfiles && (
          <Alert type="info" showIcon title={t('pages.tgWebProxy.telemt.noProfiles')} />
        )}
        {status.port443Busy && (
          <Alert type="error" showIcon title={t('pages.tgWebProxy.telemt.portBusy')} />
        )}
        {status.error && !status.port443Busy && (
          <Alert type="error" showIcon title={status.error} />
        )}
        {status.lastLog && <Typography.Text code>{status.lastLog}</Typography.Text>}
        <div style={{ marginTop: 12 }}>
          <Button type={status.hostname ? 'default' : 'primary'} href={`${basePath}panel/inbounds`}>
            {status.hostname
              ? t('pages.tgWebProxy.telemt.openInbound')
              : t('pages.tgWebProxy.telemt.createInbound')}
          </Button>
        </div>
      </Card>
    </Space>
  );
}
