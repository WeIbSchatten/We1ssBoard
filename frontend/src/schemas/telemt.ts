import { z } from 'zod';

export const TelemtWebFormSchema = z.object({
  hostname: z.string(),
  publicIp: z.string(),
  certFile: z.string(),
  keyFile: z.string(),
  carrier: z.enum(['https', 'auto']),
  routeOutbound: z.string(),
});

export type TelemtWebFormValues = z.infer<typeof TelemtWebFormSchema>;
