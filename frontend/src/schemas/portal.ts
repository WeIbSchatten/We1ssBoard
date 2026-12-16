import { z } from 'zod';

export const PortalKeySchema = z.object({
  inboundId: z.number().int(),
  hostId: z.number().int(),
  remark: z.string(),
  protocol: z.string(),
  hidden: z.boolean(),
});

export const PortalDeviceSchema = z.object({
  id: z.number().int(),
  name: z.string(),
  createdAt: z.number(),
  lastUsedAt: z.number(),
});

export const PortalFactorMethodSchema = z.enum(['totp', 'email']);

export const PortalTwoFactorSchema = z.object({
  method: z.union([PortalFactorMethodSchema, z.literal('')]),
  available: z.array(PortalFactorMethodSchema),
  byDirectory: z.boolean(),
  emailHint: z.string(),
  recoveryLeft: z.number().int(),
});

/** A login whose password was right; error tells why no code went out, if so. */
export const PortalHeldLoginSchema = z.object({
  challenge: z.string().min(1),
  method: PortalFactorMethodSchema,
  emailHint: z.string(),
  error: z.string(),
});

export const PortalFactorSetupSchema = z.object({
  secret: z.string().default(''),
  otpauthUrl: z.string().default(''),
  emailHint: z.string().default(''),
});

export const PortalRecoveryCodesSchema = z.object({ recoveryCodes: z.array(z.string()) });

export const PortalProfileSchema = z.object({
  email: z.string().min(1),
  enable: z.boolean(),
  expiryTime: z.number(),
  totalGB: z.number(),
  up: z.number(),
  down: z.number(),
  group: z.string(),
  subUrl: z.string(),
  mustChange: z.boolean(),
  ldap: z.boolean(),
  restricted: z.boolean().default(false),
  lastOnline: z.number(),
  twoFactor: PortalTwoFactorSchema,
  keys: z
    .array(PortalKeySchema)
    .nullable()
    .transform((v) => v ?? []),
  devices: z
    .array(PortalDeviceSchema)
    .nullable()
    .transform((v) => v ?? []),
  csrfToken: z.string().optional(),
});

export const PortalLoginFormSchema = z.object({
  login: z.string().trim().min(1, 'portal.login.required'),
  password: z.string().min(1, 'portal.login.required'),
});

export const PortalPasswordFormSchema = z
  .object({
    current: z.string().min(1, 'portal.login.required'),
    next: z.string().min(8, 'portal.password.weak'),
    repeat: z.string(),
  })
  .refine((v) => v.next === v.repeat, { path: ['repeat'], message: 'portal.password.mismatch' });

export type PortalKey = z.infer<typeof PortalKeySchema>;
export type PortalDevice = z.infer<typeof PortalDeviceSchema>;
export type PortalProfile = z.infer<typeof PortalProfileSchema>;
export type PortalFactorMethod = z.infer<typeof PortalFactorMethodSchema>;
export type PortalTwoFactorStatus = z.infer<typeof PortalTwoFactorSchema>;
export type PortalHeldLogin = z.infer<typeof PortalHeldLoginSchema>;
export type PortalFactorSetup = z.infer<typeof PortalFactorSetupSchema>;
export type PortalLoginFormValues = z.infer<typeof PortalLoginFormSchema>;
export type PortalPasswordFormValues = z.infer<typeof PortalPasswordFormSchema>;
