import { useTranslation } from 'react-i18next';
import { Alert, Input, Select, Switch } from 'antd';
import { useFormContext, useWatch } from 'react-hook-form';

import { FormField } from '@/components/form/rhf';
import { useOutboundTags } from '@/api/queries/useOutboundTags';
import { useTgWebProxySnapshot } from '@/api/queries/useTgWebProxy';

const MANAGED_PREFIX = 'fb:';

export default function TgWebProxyFields() {
  const { t } = useTranslation();
  const { control } = useFormContext();
  const routeThroughXray = useWatch({ control, name: 'settings.routeThroughXray' }) as
    | boolean
    | undefined;
  const { data: outboundTags } = useOutboundTags({ excludeBlackhole: true });
  const snapshot = useTgWebProxySnapshot();
  const baseOptions = (snapshot.data?.profiles ?? [])
    .filter((p) => !p.name.startsWith(MANAGED_PREFIX))
    .map((p) => ({ value: p.name, label: p.name }));
  return (
    <>
      <Alert
        type="info"
        showIcon
        title={t('pages.inbounds.tgwebproxy.hint')}
        style={{ marginBottom: 16 }}
      />
      <FormField name={['settings', 'hostname']} label={t('pages.inbounds.tgwebproxy.hostname')}>
        <Input placeholder="proxy.example.com" />
      </FormField>
      <FormField name={['settings', 'publicIp']} label={t('pages.inbounds.tgwebproxy.publicIp')}>
        <Input placeholder="203.0.113.5" />
      </FormField>
      <FormField name={['settings', 'certFile']} label={t('pages.inbounds.tgwebproxy.certFile')}>
        <Input placeholder="/root/cert/proxy.example.com/fullchain.pem" />
      </FormField>
      <FormField name={['settings', 'keyFile']} label={t('pages.inbounds.tgwebproxy.keyFile')}>
        <Input placeholder="/root/cert/proxy.example.com/privkey.pem" />
      </FormField>
      <FormField name={['settings', 'carrier']} label={t('pages.inbounds.tgwebproxy.carrier')}>
        <Select
          options={[
            { value: 'https', label: t('pages.inbounds.tgwebproxy.carrierHttps') },
            { value: 'auto', label: t('pages.inbounds.tgwebproxy.carrierAuto') },
          ]}
        />
      </FormField>
      <FormField
        name={['settings', 'baseProfile']}
        label={t('pages.inbounds.tgwebproxy.baseProfile')}
        tooltip={t('pages.inbounds.tgwebproxy.baseProfileHint')}
      >
        <Select
          allowClear
          loading={snapshot.isLoading}
          placeholder="default"
          options={baseOptions}
        />
      </FormField>
      <FormField
        name={['settings', 'routeThroughXray']}
        label={t('pages.inbounds.form.mtgRouteThroughXray')}
        valueProp="checked"
      >
        <Switch />
      </FormField>
      {routeThroughXray && (
        <FormField
          name={['settings', 'outboundTag']}
          label={t('pages.inbounds.form.mtgRouteOutbound')}
        >
          <Select
            allowClear
            showSearch
            placeholder={t('pages.inbounds.form.mtgRouteOutboundPlaceholder')}
            options={(outboundTags ?? []).map((tag) => ({ value: tag, label: tag }))}
          />
        </FormField>
      )}
    </>
  );
}
