import { useTranslation } from 'react-i18next';
import { Alert, Button, Form, Input, Select, Spin } from 'antd';
import { FormProvider } from 'react-hook-form';

import { FormField, useZodForm } from '@/components/form/rhf';
import { useOutboundTags } from '@/api/queries/useOutboundTags';
import { useSaveTelemtSettings, useTelemtSettings } from '@/api/queries/useMtprotoEngine';
import { TelemtWebFormSchema } from '@/schemas/telemt';
import type { TelemtWebFormValues } from '@/schemas/telemt';
import type { TgWebProxyTelemtSettings } from '@/generated/types';
import { getMessage } from '@/utils/messageBus';

function TelemtSettingsForm({ initial }: { initial: TgWebProxyTelemtSettings }) {
  const { t } = useTranslation();
  const outbounds = useOutboundTags({ excludeBlackhole: true });
  const save = useSaveTelemtSettings();
  const methods = useZodForm<TelemtWebFormValues>(TelemtWebFormSchema, {
    defaultValues: {
      hostname: initial.hostname,
      publicIp: initial.publicIp,
      certFile: initial.certFile,
      keyFile: initial.keyFile,
      carrier: initial.carrier === 'auto' ? 'auto' : 'https',
      routeOutbound: initial.routeOutbound,
    },
  });

  const onSubmit = async (values: TelemtWebFormValues) => {
    const msg = await save.mutateAsync({ ...values, socksPort: initial.socksPort });
    if (msg?.success) getMessage().success(t('pages.tgWebProxy.telemt.saved'));
    else getMessage().error(msg?.msg || t('somethingWentWrong'));
  };

  const routeOptions = [
    { value: '', label: t('pages.tgWebProxy.telemt.routeDirect') },
    ...(outbounds.data ?? []).map((tag) => ({ value: tag, label: tag })),
  ];

  return (
    <FormProvider {...methods}>
      <Form layout="vertical" onFinish={methods.handleSubmit(onSubmit)} style={{ maxWidth: 560 }}>
        <Alert
          type="info"
          showIcon
          title={t('pages.tgWebProxy.telemt.hint')}
          style={{ marginBottom: 16 }}
        />
        <FormField name="hostname" label={t('pages.tgWebProxy.telemt.hostname')}>
          <Input placeholder="proxy.example.com" />
        </FormField>
        <FormField name="publicIp" label={t('pages.tgWebProxy.telemt.publicIp')}>
          <Input placeholder="203.0.113.5" />
        </FormField>
        <FormField name="certFile" label={t('pages.tgWebProxy.telemt.certFile')}>
          <Input placeholder="/root/cert/proxy.example.com/fullchain.pem" />
        </FormField>
        <FormField name="keyFile" label={t('pages.tgWebProxy.telemt.keyFile')}>
          <Input placeholder="/root/cert/proxy.example.com/privkey.pem" />
        </FormField>
        <FormField name="carrier" label={t('pages.tgWebProxy.telemt.carrier')}>
          <Select
            options={[
              { value: 'https', label: t('pages.tgWebProxy.telemt.carrierHttps') },
              { value: 'auto', label: t('pages.tgWebProxy.telemt.carrierAuto') },
            ]}
          />
        </FormField>
        <FormField name="routeOutbound" label={t('pages.tgWebProxy.telemt.routeOutbound')}>
          <Select options={routeOptions} loading={outbounds.isLoading} />
        </FormField>
        <Button type="primary" htmlType="submit" loading={save.isPending}>
          {t('pages.tgWebProxy.telemt.save')}
        </Button>
      </Form>
    </FormProvider>
  );
}

export default function TelemtSettingsTab() {
  const settings = useTelemtSettings();
  if (!settings.data) return <Spin />;
  return <TelemtSettingsForm key={settings.dataUpdatedAt} initial={settings.data} />;
}
