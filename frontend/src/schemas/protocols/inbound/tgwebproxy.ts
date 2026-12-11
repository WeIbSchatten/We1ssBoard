import { z } from 'zod';

// A client attached to the TG Web Proxy inbound; its own profile and secret live in the telemt store.
export const TgWebProxyClientSchema = z.object({
  email: z.string().min(1),
  enable: z.boolean().default(true),
});
export type TgWebProxyClient = z.infer<typeof TgWebProxyClientSchema>;

// Served by telemt behind the panel's TLS frontend on 443, so it has no stream settings or sniffing.
export const TgWebProxyInboundSettingsSchema = z.object({
  hostname: z.string().default(''),
  publicIp: z.string().default(''),
  certFile: z.string().default(''),
  keyFile: z.string().default(''),
  carrier: z.enum(['https', 'auto']).default('https'),
  routeThroughXray: z.boolean().optional(),
  outboundTag: z.string().optional(),
  routeXrayPort: z.number().int().min(0).max(65535).optional(),
  baseProfile: z.string().default(''),
  clients: z.array(TgWebProxyClientSchema).default([]),
});
export type TgWebProxyInboundSettings = z.infer<typeof TgWebProxyInboundSettingsSchema>;
