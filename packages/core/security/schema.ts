import { z } from "zod";

const nonnegInt = z.number().int().nonnegative().nullish().transform(value => value ?? 0);

export const EncryptionStatusSchema = z.object({
  active_key_version: nonnegInt,
  active_key_created_at: z.string().nullish().transform(value => value ?? null),
  last_rotated_at: z.string().nullish().transform(value => value ?? null),
  retired_key_count: nonnegInt,
  encrypted_secret_count: nonnegInt,
  reencrypted_count: nonnegInt,
}).transform(row => ({
  activeKeyVersion: row.active_key_version,
  activeKeyCreatedAt: row.active_key_created_at,
  lastRotatedAt: row.last_rotated_at,
  retiredKeyCount: row.retired_key_count,
  encryptedSecretCount: row.encrypted_secret_count,
  reencryptedCount: row.reencrypted_count,
}));

export type EncryptionStatus = z.infer<typeof EncryptionStatusSchema>;

const EncryptionStatusEnvelopeSchema = z.union([
  z.object({ encryption: EncryptionStatusSchema }).transform(({ encryption }) => encryption),
  z.object({ status: EncryptionStatusSchema }).transform(({ status }) => status),
]);

export function parseEncryptionStatusResponse(data: unknown): EncryptionStatus {
  const envelope = EncryptionStatusEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return EncryptionStatusSchema.parse(data);
}
