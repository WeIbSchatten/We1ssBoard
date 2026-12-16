import { useState } from 'react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Form, Input, Space } from 'antd';

import { PortalApiError } from './portalApi';
import { portalErrorText } from './portalErrors';
import { useCountdown } from './useCountdown';

// The server mails a client at most one code a minute.
const MAIL_PAUSE = 60;

interface Props {
  submitText: string;
  onSubmit: (code: string) => Promise<void>;
  /** Returns true when the caller deals with the error itself. */
  onError?: (err: unknown) => boolean;
  /** Recovery codes are accepted too; startWithRecovery asks for one at once. */
  recovery?: boolean;
  startWithRecovery?: boolean;
  onSend?: () => Promise<void>;
  /** A code went out before this form opened. */
  alreadySent?: boolean;
  danger?: boolean;
  block?: boolean;
  onCancel: () => void;
  cancelText?: string;
  children?: (recovery: boolean) => ReactNode;
}

export default function PortalCodeForm({
  submitText,
  onSubmit,
  onError,
  recovery,
  startWithRecovery,
  onSend,
  alreadySent,
  danger,
  block,
  onCancel,
  cancelText,
  children,
}: Props) {
  const { t } = useTranslation();
  const [code, setCode] = useState('');
  const [byRecovery, setByRecovery] = useState(!!startWithRecovery);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(!!alreadySent);
  const [wait, startWait] = useCountdown(alreadySent ? MAIL_PAUSE : 0);

  const run = async (action: () => Promise<void>, failed?: (err: unknown) => void) => {
    setBusy(true);
    setError('');
    try {
      await action();
    } catch (err) {
      failed?.(err);
      if (!onError?.(err)) setError(portalErrorText(t, err));
    } finally {
      setBusy(false);
    }
  };
  const submit = () => {
    if (code.trim()) void run(() => onSubmit(code.trim()));
  };
  const send = () =>
    run(
      async () => {
        await onSend?.();
        setSent(true);
        startWait(MAIL_PAUSE);
      },
      (err) => {
        if (err instanceof PortalApiError && err.retryAfter) startWait(err.retryAfter);
      },
    );
  const sendText = t(sent ? 'portal.twoFactor.resend' : 'portal.twoFactor.sendCode');

  return (
    <Form layout="vertical" onFinish={submit}>
      {children?.(byRecovery)}
      <Form.Item
        label={t(byRecovery ? 'portal.twoFactor.recoveryCode' : 'portal.twoFactor.code')}
        htmlFor="portal-code"
      >
        <Input
          id="portal-code"
          className="portal-code-input"
          dir="ltr"
          autoFocus
          autoComplete={byRecovery ? 'off' : 'one-time-code'}
          inputMode={byRecovery ? 'text' : 'numeric'}
          value={code}
          onChange={(e) => setCode(e.target.value)}
        />
      </Form.Item>
      {error && <Alert type="error" showIcon title={error} className="portal-form-error" />}
      <Button
        type="primary"
        danger={danger}
        htmlType="submit"
        block={block}
        loading={busy}
        disabled={!code.trim()}
      >
        {submitText}
      </Button>
      <Space wrap className="portal-code-links">
        {onSend && !byRecovery && (
          <Button type="link" disabled={busy || wait > 0} onClick={send}>
            {wait > 0 ? `${sendText} (${wait})` : sendText}
          </Button>
        )}
        {recovery && (
          <Button
            type="link"
            onClick={() => {
              setByRecovery(!byRecovery);
              setCode('');
              setError('');
            }}
          >
            {t(byRecovery ? 'portal.twoFactor.useCode' : 'portal.twoFactor.useRecovery')}
          </Button>
        )}
        <Button type="link" onClick={onCancel}>
          {cancelText ?? t('cancel')}
        </Button>
      </Space>
    </Form>
  );
}
