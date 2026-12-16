import { useTranslation } from 'react-i18next';
import { Alert, Typography } from 'antd';

import type { PortalHeldLogin } from '@/schemas/portal';
import PortalCodeForm from './PortalCodeForm';
import { PortalApiError, portalApi } from './portalApi';
import { portalErrorText } from './portalErrors';

interface Props {
  held: PortalHeldLogin;
  onDone: () => void;
  onBack: (message?: string) => void;
}

export default function PortalSecondStep({ held, onDone, onBack }: Props) {
  const { t } = useTranslation();
  const byMail = held.method === 'email';
  const notMailed = byMail && held.error !== 'two_factor_required';

  return (
    <div className="portal-form">
      <Typography.Title level={4}>{t('portal.twoFactor.stepTitle')}</Typography.Title>
      {notMailed && (
        <Alert
          type="warning"
          showIcon
          title={t('portal.twoFactor.emailUnavailable')}
          className="portal-form-error"
        />
      )}
      <PortalCodeForm
        block
        recovery
        startWithRecovery={notMailed}
        submitText={t('portal.login.submit')}
        onSubmit={async (code) => {
          await portalApi.verifyLogin(held.challenge, code);
          onDone();
        }}
        onError={(err) => {
          if (!(err instanceof PortalApiError) || err.code !== 'login_expired') return false;
          onBack(portalErrorText(t, err));
          return true;
        }}
        onSend={byMail ? () => portalApi.resendLoginCode(held.challenge) : undefined}
        alreadySent={byMail}
        onCancel={() => onBack()}
        cancelText={t('portal.twoFactor.back')}
      >
        {(recovery) =>
          !recovery && (
            <Typography.Paragraph type="secondary">
              {byMail
                ? t('portal.twoFactor.mailed', { email: held.emailHint })
                : t('portal.twoFactor.stepTotp')}
            </Typography.Paragraph>
          )
        }
      </PortalCodeForm>
    </div>
  );
}
