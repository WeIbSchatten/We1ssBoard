import { useTranslation } from 'react-i18next';
import { Alert, Button, Card, Descriptions, Modal, Space, Tag, Typography } from 'antd';

import { useMtprotoEngine, useSwitchMtprotoEngine } from '@/api/queries/useMtprotoEngine';
import { getMessage } from '@/utils/messageBus';

export default function EngineCard() {
  const { t } = useTranslation();
  const [modal, contextHolder] = Modal.useModal();
  const engine = useMtprotoEngine();
  const switchEngine = useSwitchMtprotoEngine();
  const status = engine.data;
  const onTelemt = status?.engine === 'telemt';
  const target = onTelemt ? 'legacy' : 'telemt';

  const confirmSwitch = () => {
    modal.confirm({
      title: t('pages.tgWebProxy.engine.confirmTitle'),
      content: onTelemt
        ? t('pages.tgWebProxy.engine.confirmLegacy')
        : t('pages.tgWebProxy.engine.confirmTelemt'),
      onOk: async () => {
        const msg = await switchEngine.mutateAsync(target);
        if (!msg?.success) getMessage().error(msg?.msg || t('somethingWentWrong'));
      },
    });
  };

  return (
    <Card size="small" title={t('pages.tgWebProxy.engine.title')} loading={engine.isLoading}>
      {contextHolder}
      {status && (
        <Space direction="vertical" style={{ width: '100%' }}>
          <Descriptions size="small" column={1}>
            <Descriptions.Item label={t('pages.tgWebProxy.engine.current')}>
              <Tag color={onTelemt ? 'blue' : 'default'}>
                {onTelemt
                  ? t('pages.tgWebProxy.engine.telemt')
                  : t('pages.tgWebProxy.engine.legacy')}
              </Tag>
              {status.telemtVersion && (
                <Typography.Text type="secondary">
                  {t('pages.tgWebProxy.engine.version', { version: status.telemtVersion })}
                </Typography.Text>
              )}
            </Descriptions.Item>
          </Descriptions>
          {!status.telemtAvailable && (
            <Alert
              type="warning"
              showIcon
              title={t('pages.tgWebProxy.engine.unavailable', { error: status.telemtError })}
            />
          )}
          {status.lastBackup && (
            <Alert
              type="info"
              showIcon
              title={t('pages.tgWebProxy.engine.backup', { path: status.lastBackup })}
            />
          )}
          <Button
            type={onTelemt ? 'default' : 'primary'}
            disabled={!onTelemt && !status.telemtAvailable}
            loading={switchEngine.isPending}
            onClick={confirmSwitch}
          >
            {onTelemt
              ? t('pages.tgWebProxy.engine.switchToLegacy')
              : t('pages.tgWebProxy.engine.switchToTelemt')}
          </Button>
        </Space>
      )}
    </Card>
  );
}
