import { useTranslation } from 'react-i18next';
import { Button, Descriptions, Typography } from 'antd';
import { DownloadOutlined } from '@ant-design/icons';

const APP_URL = 'https://github.com/WeIbSchatten/We1ssConnect/releases/latest';

/** What a directory client sees instead of its link and keys. */
export default function PortalConnectApp({ server }: { server: string }) {
  const { t } = useTranslation();
  return (
    <div className="portal-section">
      <Typography.Paragraph type="secondary">{t('portal.connect.hint')}</Typography.Paragraph>
      <Descriptions size="small" column={1} bordered className="portal-form-error">
        <Descriptions.Item label={t('portal.connect.server')}>
          <Typography.Text copyable>{server}</Typography.Text>
        </Descriptions.Item>
      </Descriptions>
      <Button
        type="primary"
        icon={<DownloadOutlined />}
        href={APP_URL}
        target="_blank"
        rel="noreferrer"
      >
        {t('portal.connect.download')}
      </Button>
    </div>
  );
}
