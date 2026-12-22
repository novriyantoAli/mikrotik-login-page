import { describe, expect, it } from 'vitest';

import {
  AdminSubscriberFilterSchema,
  AdminSubscriberListResponseSchema,
  AdminSubscriberSchema,
  AdminSubscriberVerificationSchema,
  SUBSCRIBER_SOURCE_NOTE,
  subscriberStateLabels,
  toQueryParams,
} from '$lib/domains/subscribers/schemas/subscriber.schema';
import { loadContract } from '../support/contracts';

// The same fixture is decoded by the backend integration tests, so a field one side
// forgets fails here or there.
describe('admin subscriber contract fixture', () => {
  it('decodes one page of subscribers with its aggregate and snapshot', () => {
    const envelope = AdminSubscriberListResponseSchema.parse(
      loadContract('admin-subscribers.response.json'),
    );

    expect(envelope.total_count).toBe(1);
    expect(envelope.page).toBe(1);
    expect(envelope.page_size).toBe(20);

    const row = envelope.data[0];
    expect(row.phone_number).toBe('6281234567890');
    // Three purchases are one subscriber: the aggregate, not three rows.
    expect(row.purchase_count).toBe(3);
    // The newest purchase's snapshot, not the current catalog row (ADR 0026).
    expect(row.package_name).toBe('Paket Harian');
    expect(row.amount_idr).toBe(5000);
    expect(subscriberStateLabels[row.state]).toBe('Hampir habis');
  });

  it('is strict, so a row that grows a field fails to parse', () => {
    const fixture = loadContract('admin-subscribers.response.json') as {
      data: Record<string, unknown>[];
    };

    expect(() =>
      AdminSubscriberSchema.parse({
        ...fixture.data[0],
        freeradius_expiry: '2026-10-24T09:00:00Z',
      }),
    ).toThrow();
  });

  it('decodes the verification, including a side that holds no Active Period', () => {
    const verification = AdminSubscriberVerificationSchema.parse(
      loadContract('admin-subscriber-verify.response.json'),
    );

    expect(verification.data.match).toBe(false);
    expect(verification.data.app_expiry).toBe('2026-10-24T08:00:00Z');
    expect(verification.data.freeradius_expiry).toBe('2026-10-24T09:00:00Z');

    const unknown = AdminSubscriberVerificationSchema.parse({
      data: { app_expiry: null, freeradius_expiry: null, match: false },
    });
    expect(unknown.data.app_expiry).toBeNull();
  });

  it('leaves empty filter values out of the query string', () => {
    const filter = AdminSubscriberFilterSchema.parse({
      phone_number: ' 081200000001 ',
      expires_from: '',
      expires_to: '2026-10-24',
    });

    expect(toQueryParams(filter)).toEqual({
      phone_number: '081200000001',
      expires_to: '2026-10-24',
      page: 1,
      page_size: 20,
    });
  });

  it('states its own limit in words the screen can print', () => {
    // The ticket's rule: the boundary is on the page, not only in a document.
    expect(SUBSCRIBER_SOURCE_NOTE).toBe('menurut catatan pembelian aplikasi');
  });
});
