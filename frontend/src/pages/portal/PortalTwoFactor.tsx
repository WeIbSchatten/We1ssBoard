import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Form, Input, QRCode, Space, Tag, Typography } from 'antd';

import type {
  PortalFactorMethod,
  PortalFactorSetup,
  PortalTwoFactorStatus,
} from '@/schemas/portal';
import PortalCodeForm from './PortalCodeForm';
import { PortalApiError, portalApi } from './portalApi';
import { isUnauthorized, portalErrorText } from './portalErrors';

interface Props {
  status: PortalTwoFactorStatus;
  readOnly: boolean;
  onChanged: () => Promise<unknown> | void;
  onUnauthorized: () => void;
}

type Step =
  | { name: 'idle' }
  | { name: 'password'; method: PortalFactorMethod; error?: string }
  | { name: 'confirm'; method: PortalFactorMethod; setup: PortalFactorSetup }
  | { name: 'disable' }
  | { name: 'renew' }
  | { name: 'codes'; codes: string[] };

interface PasswordStepProps {
  initialError?: string;
  onSubmit: (password: string) => Promise<void>;
  onCancel: () => void;
}

function PasswordStep({ initialError = '', onSubmit, onCancel }: PasswordStepProps) {
  const { t } = useTranslation();
  const [password, setPassword] = useState('');
  const [error, setError] = useState(initialError);
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    if (!password) return;
    setBusy(true);
    setError('');
    try {
      await onSubmit(password);
    } catch (err) {
      setError(portalErrorText(t, err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Form layout="vertical" onFinish={submit}>
      <Typography.Paragraph>{t('portal.twoFactor.passwordPrompt')}</Typography.Paragraph>
      <Form.Item label={t('portal.login.password')} htmlFor="portal-2fa-password">
        <Input.Password
          id="portal-2fa-password"
          autoFocus
          autoComplete="current-password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </Form.Item>
      {error && <Alert type="error" showIcon title={error} className="portal-form-error" />}
      <Space>
        <Button type="primary" htmlType="submit" loading={busy} disabled={!password}>
          {t('portal.twoFactor.next')}
        </Button>
        <Button onClick={onCancel}>{t('cancel')}</Button>
      </Space>
    </Form>
  );
}

function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const { t } = useTranslation();
  return (
    <>
      <Typography.Paragraph strong>{t('portal.twoFactor.recoveryTitle')}</Typography.Paragraph>
      <Alert
        type="warning"
        showIcon
        title={t('portal.twoFactor.recoveryHint')}
        className="portal-form-error"
      />
      <ul className="portal-recovery" dir="ltr">
        {codes.map((code) => (
          <li key={code}>
            <Typography.Text code>{code}</Typography.Text>
          </li>
        ))}
      </ul>
      <Space wrap>
        <Button type="primary" onClick={onDone}>
          {t('portal.twoFactor.saved')}
        </Button>
        <Typography.Text copyable={{ text: codes.join('\n') }}>{t('copy')}</Typography.Text>
      </Space>
    </>
  );
}

export default function PortalTwoFactor({ status, readOnly, onChanged, onUnauthorized }: Props) {
  const { t } = useTranslation();
  const [step, setStep] = useState<Step>({ name: 'idle' });
  const idle = () => setStep({ name: 'idle' });
  const methodName = (method: PortalFactorMethod) =>
    method === 'totp'
      ? t('portal.twoFactor.totp')
      : t('portal.twoFactor.email', { email: status.emailHint });

  // An ended session closes the page; a setup that ran out starts again from the password.
  const onError = (err: unknown) => {
    if (isUnauthorized(err)) {
      onUnauthorized();
      return true;
    }
    const code = err instanceof PortalApiError ? err.code : '';
    // Another tab, or an answer that got lost, has already done it.
    if (code === 'two_factor_on' || code === 'two_factor_off') {
      idle();
      void onChanged();
      return true;
    }
    if (step.name === 'confirm' && code === 'login_expired') {
      setStep({ name: 'password', method: step.method, error: portalErrorText(t, err) });
      return true;
    }
    return false;
  };
  const showCodes = async (codes: string[]) => {
    setStep({ name: 'codes', codes });
    await onChanged();
  };
  const startSetup = async (method: PortalFactorMethod, password: string) => {
    try {
      setStep({ name: 'confirm', method, setup: await portalApi.setupFactor(method, password) });
    } catch (err) {
      if (!isUnauthorized(err)) throw err;
      onUnauthorized();
    }
  };

  let body;
  if (step.name === 'codes') {
    body = <RecoveryCodes codes={step.codes} onDone={idle} />;
  } else if (step.name === 'password') {
    const { method, error } = step;
    body = (
      <PasswordStep
        initialError={error}
        onCancel={idle}
        onSubmit={(password) => startSetup(method, password)}
      />
    );
  } else if (step.name === 'confirm') {
    const { method, setup } = step;
    body = (
      <PortalCodeForm
        submitText={t('portal.twoFactor.turnOn')}
        onSubmit={async (code) => showCodes(await portalApi.enableFactor(code))}
        onError={onError}
        onCancel={idle}
      >
        {() =>
          method === 'totp' ? (
            <>
              <Typography.Paragraph>{t('portal.twoFactor.scan')}</Typography.Paragraph>
              <QRCode
                className="portal-qr"
                value={setup.otpauthUrl}
                size={180}
                type="svg"
                bordered={false}
                color="#000000"
                bgColor="#ffffff"
              />
              <Typography.Paragraph>
                {t('portal.twoFactor.key')}:{' '}
                <Typography.Text code copyable>
                  {setup.secret}
                </Typography.Text>
              </Typography.Paragraph>
            </>
          ) : (
            <Typography.Paragraph>
              {t('portal.twoFactor.mailed', { email: setup.emailHint })}
            </Typography.Paragraph>
          )
        }
      </PortalCodeForm>
    );
  } else if (step.name === 'disable' || step.name === 'renew') {
    const disable = step.name === 'disable';
    body = (
      <PortalCodeForm
        recovery
        danger={disable}
        submitText={t(disable ? 'portal.twoFactor.turnOff' : 'portal.twoFactor.newRecovery')}
        onSubmit={async (code) => {
          if (!disable) {
            await showCodes(await portalApi.newRecoveryCodes(code));
            return;
          }
          await portalApi.disableFactor(code);
          idle();
          await onChanged();
        }}
        onError={onError}
        onSend={status.method === 'email' ? portalApi.sendFactorCode : undefined}
        onCancel={idle}
      >
        {(recovery) =>
          !recovery &&
          status.method === 'totp' && (
            <Typography.Paragraph>{t('portal.twoFactor.stepTotp')}</Typography.Paragraph>
          )
        }
      </PortalCodeForm>
    );
  } else if (status.method) {
    body = (
      <>
        <Typography.Paragraph>
          <Tag color="green" className="portal-2fa-tag">
            {methodName(status.method)}
          </Tag>
          {t('portal.twoFactor.recoveryLeft', { count: status.recoveryLeft })}
        </Typography.Paragraph>
        <Space wrap>
          <Button onClick={() => setStep({ name: 'renew' })}>
            {t('portal.twoFactor.newRecovery')}
          </Button>
          <Button danger onClick={() => setStep({ name: 'disable' })}>
            {t('portal.twoFactor.turnOff')}
          </Button>
        </Space>
      </>
    );
  } else if (status.byDirectory) {
    body = <Alert type="info" showIcon title={t('portal.twoFactor.byDirectory')} />;
  } else {
    body = (
      <>
        <Typography.Paragraph type="secondary">
          <Tag className="portal-2fa-tag">{t('portal.twoFactor.off')}</Tag>
          {t('portal.twoFactor.hint')}
        </Typography.Paragraph>
        <Space wrap>
          {status.available.map((method) => (
            <Button
              key={method}
              disabled={readOnly}
              onClick={() => setStep({ name: 'password', method })}
            >
              {methodName(method)}
            </Button>
          ))}
        </Space>
      </>
    );
  }

  return (
    <div className="portal-section portal-form-inline portal-2fa">
      <Typography.Title level={5}>{t('portal.twoFactor.title')}</Typography.Title>
      {body}
    </div>
  );
}
