import { AppError, apiClient } from '$lib/api/client';

import {
  AdminSubscriberFilterSchema,
  AdminSubscriberListResponseSchema,
  AdminSubscriberVerificationSchema,
  toQueryParams,
  type AdminSubscriberFilter,
  type AdminSubscriberListResponse,
  type AdminSubscriberVerification,
} from '../schemas/subscriber.schema';

/**
 * The panel's subscriber HTTP surface. `queries/` depends on this interface, so a
 * test can swap the implementation without touching a component. Every response is
 * parsed through the schema before it returns: an unexpected shape fails here, not
 * inside a table cell.
 */
export interface SubscriberApi {
  list(filter: AdminSubscriberFilter): Promise<AdminSubscriberListResponse>;
  /** The per-row comparison with FreeRADIUS. Never cached: it is a live read. */
  verify(phoneNumber: string): Promise<AdminSubscriberVerification>;
}

export const subscriberApi: SubscriberApi = {
  async list(filter: AdminSubscriberFilter): Promise<AdminSubscriberListResponse> {
    const parsed = AdminSubscriberFilterSchema.parse(filter);
    const { data } = await apiClient.get('/admin/subscribers', {
      params: toQueryParams(parsed),
    });

    const response = AdminSubscriberListResponseSchema.safeParse(data);
    if (!response.success) {
      throw new AppError('Respons server tidak sesuai dengan kontrak panel.');
    }
    return response.data;
  },

  async verify(phoneNumber: string): Promise<AdminSubscriberVerification> {
    // The Phone Number travels in the path and nowhere else: this is a read about
    // one buyer, not a search, and the answer must not be cached like a list.
    const { data } = await apiClient.get(
      `/admin/subscribers/${encodeURIComponent(phoneNumber)}/verify`,
    );

    const response = AdminSubscriberVerificationSchema.safeParse(data);
    if (!response.success) {
      throw new AppError('Respons verifikasi tidak sesuai dengan kontrak panel.');
    }
    return response.data;
  },
};
