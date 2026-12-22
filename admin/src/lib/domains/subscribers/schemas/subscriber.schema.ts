import { z } from 'zod';

import { formatPriceIDR } from '$lib/utils';

/**
 * The panel's subscriber contract (PRD slice 2 butir 3). Field names mirror
 * `backend/internal/application/transaction/dto/subscriber.dto.go`, and the shared
 * fixture `contracts/admin-subscribers.response.json` is what both sides are tested
 * against.
 *
 * The list is an aggregate of the application's own provisioned Transaction rows,
 * never a read of FreeRADIUS. That limit is the whole point of the screen, so the
 * copy that states it lives here next to the schema rather than in a template: a
 * component that drifts from it is a component that promises more than the endpoint
 * can answer.
 */

/** The three states one Active Period can be in, computed from Account Status's threshold. */
export const SUBSCRIBER_STATES = ['active', 'expiring', 'expired'] as const;
export const SubscriberStateSchema = z.enum(SUBSCRIBER_STATES);
export type SubscriberState = z.infer<typeof SubscriberStateSchema>;

/** One row of GET /api/admin/subscribers. */
export const AdminSubscriberSchema = z
  .object({
    phone_number: z.string().min(1),
    package_id: z.number().int().positive(),
    // The newest purchase's snapshot, never the current catalog row (ADR 0026).
    package_name: z.string().min(1),
    amount_idr: z.number().int().nonnegative(),
    // A buyer who extended twice is one row with two purchases.
    purchase_count: z.number().int().positive(),
    state: SubscriberStateSchema,
    // The last Active Period end across those purchases, as this application
    // recorded it — not as FreeRADIUS currently holds it. Verification is separate.
    app_expires_at: z.string().min(1),
    last_purchase_at: z.string().min(1),
  })
  .strict();
export type AdminSubscriber = z.infer<typeof AdminSubscriberSchema>;

/** The shared pagination envelope every list in the panel answers with. */
export const AdminSubscriberListResponseSchema = z
  .object({
    data: z.array(AdminSubscriberSchema),
    total_count: z.number().int().nonnegative(),
    page: z.number().int().positive(),
    page_size: z.number().int().positive(),
  })
  .strict();
export type AdminSubscriberListResponse = z.infer<typeof AdminSubscriberListResponseSchema>;

/**
 * `GET /api/admin/subscribers/{phone_number}/verify`. A null side means that side
 * holds no Active Period at all, which is not the same as holding a different one.
 * A FreeRADIUS outage is not this shape: it is a 503, so a broken MySQL can never
 * arrive here as `match: false`.
 */
export const AdminSubscriberVerificationSchema = z
  .object({
    data: z
      .object({
        app_expiry: z.string().nullable(),
        freeradius_expiry: z.string().nullable(),
        match: z.boolean(),
      })
      .strict(),
  })
  .strict();
export type AdminSubscriberVerification = z.infer<typeof AdminSubscriberVerificationSchema>;

/**
 * How one verification attempt reads on screen. "Tidak dapat diverifikasi" is its
 * own kind, not a mismatch: a MySQL outage must never be rendered as a buyer whose
 * account is wrong (PRD slice 2 butir 3).
 */
export interface SubscriberVerificationResult {
  phoneNumber: string;
  kind: 'match' | 'mismatch' | 'unavailable' | 'failed';
  appExpiry: string | null;
  freeradiusExpiry: string | null;
  message?: string;
}

export const MAX_SUBSCRIBER_PAGE_SIZE = 100;
export const DEFAULT_SUBSCRIBER_PAGE_SIZE = 20;

/**
 * The search an operator runs. `expires_from`/`expires_to` bound the Active Period
 * end (`YYYY-MM-DD`, both days included); an empty filter is "everyone, soonest
 * expiring first".
 */
export const AdminSubscriberFilterSchema = z.object({
  phone_number: z.string().trim().optional(),
  expires_from: z.string().trim().optional(),
  expires_to: z.string().trim().optional(),
  page: z.number().int().positive().default(1),
  page_size: z
    .number()
    .int()
    .positive()
    .max(MAX_SUBSCRIBER_PAGE_SIZE)
    .default(DEFAULT_SUBSCRIBER_PAGE_SIZE),
});
export type AdminSubscriberFilter = z.infer<typeof AdminSubscriberFilterSchema>;

/** The filter the panel sends as a query string: empty values are left out. */
export function toQueryParams(filter: AdminSubscriberFilter): Record<string, string | number> {
  const params: Record<string, string | number> = {
    page: filter.page,
    page_size: filter.page_size,
  };
  if (filter.phone_number) {
    params.phone_number = filter.phone_number;
  }
  if (filter.expires_from) {
    params.expires_from = filter.expires_from;
  }
  if (filter.expires_to) {
    params.expires_to = filter.expires_to;
  }
  return params;
}

/** Human copy for the derived state the operator reads next to a subscriber. */
export const subscriberStateLabels: Record<SubscriberState, string> = {
  active: 'Aktif',
  expiring: 'Hampir habis',
  expired: 'Kedaluwarsa',
};

/**
 * The sentence that keeps this screen honest, in the words the ticket asks for. It
 * is exported so a test can assert it is on the page, not only in this comment.
 */
export const SUBSCRIBER_SOURCE_NOTE = 'menurut catatan pembelian aplikasi';

/** What the note means in one more sentence, for the header's description. */
export const SUBSCRIBER_SOURCE_DETAIL =
  'Daftar ini dibaca dari Transaction yang sudah diprovisioning, bukan dari FreeRADIUS. ' +
  'Akun yang dibuat langsung di FreeRADIUS tidak muncul di sini sampai diverifikasi satu per satu.';

export function formatPrice(amountIDR: number): string {
  return formatPriceIDR(amountIDR);
}
