import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { keys } from '@/api/queryKeys';
import { EngineStatusSchema, TgWebProxyTelemtSettingsSchema } from '@/generated/zod';
import type { EngineStatus, TgWebProxyTelemtSettings } from '@/generated/types';
import { HttpUtil } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';

const JSON_HEADERS = { headers: { 'Content-Type': 'application/json' } };

async function fetchEngine(): Promise<EngineStatus> {
  const msg = await HttpUtil.get('/panel/api/mtprotoEngine/status', undefined, { silent: true });
  if (!msg?.success) throw new Error(msg?.msg || 'Failed to fetch the MTProto engine');
  const validated = parseMsg(msg, EngineStatusSchema, 'mtprotoEngine/status');
  if (!validated.obj) throw new Error('Empty MTProto engine status');
  return validated.obj;
}

export function useMtprotoEngine() {
  return useQuery({ queryKey: keys.tgWebProxy.engine(), queryFn: fetchEngine });
}

// Switching changes what the whole TG Web Proxy page shows, so everything under it refetches.
export function useSwitchMtprotoEngine() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (engine: 'legacy' | 'telemt') =>
      HttpUtil.post<EngineStatus>('/panel/api/mtprotoEngine/switch', { engine }, JSON_HEADERS),
    onSuccess: (msg) => {
      if (msg?.success && msg.obj) queryClient.setQueryData(keys.tgWebProxy.engine(), msg.obj);
      void queryClient.invalidateQueries({ queryKey: keys.tgWebProxy.root() });
    },
  });
}

async function fetchTelemtSettings(): Promise<TgWebProxyTelemtSettings> {
  const msg = await HttpUtil.get('/panel/api/tgWebProxy/telemt', undefined, { silent: true });
  if (!msg?.success) throw new Error(msg?.msg || 'Failed to fetch telemt web-proxy settings');
  const validated = parseMsg(msg, TgWebProxyTelemtSettingsSchema, 'tgWebProxy/telemt');
  if (!validated.obj) throw new Error('Empty telemt web-proxy settings');
  return validated.obj;
}

export function useTelemtSettings() {
  return useQuery({ queryKey: keys.tgWebProxy.telemt(), queryFn: fetchTelemtSettings });
}

export function useSaveTelemtSettings() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: TgWebProxyTelemtSettings) =>
      HttpUtil.post<TgWebProxyTelemtSettings>(
        '/panel/api/tgWebProxy/telemt',
        settings,
        JSON_HEADERS,
      ),
    onSuccess: (msg) => {
      if (msg?.success) void queryClient.invalidateQueries({ queryKey: keys.tgWebProxy.root() });
    },
  });
}
