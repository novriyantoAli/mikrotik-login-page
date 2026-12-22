import { createMutation, createQuery } from '@tanstack/svelte-query';

import { subscriberApi } from '../api/subscriber.api';
import type { AdminSubscriberFilter } from '../schemas/subscriber.schema';

/** Query keys for this domain. Components never write literal keys. */
export const subscriberKeys = {
  all: ['admin-subscribers'] as const,
  list: (filter: AdminSubscriberFilter) => [...subscriberKeys.all, 'list', filter] as const,
};

/**
 * One page of the panel's subscriber list. The filter is a thunk so the query
 * re-derives when the operator changes it, and the whole filter is part of the key,
 * so two searches never share a cached page.
 */
export function createAdminSubscriberListQuery(filter: () => AdminSubscriberFilter) {
  return createQuery(() => {
    const current = filter();
    return {
      queryKey: subscriberKeys.list(current),
      queryFn: () => subscriberApi.list(current),
      // The aggregate moves only when a purchase provisions, so a short staleness
      // keeps the screen calm while the operator works the list.
      staleTime: 15_000,
    };
  });
}

/**
 * Verify one subscriber against FreeRADIUS. A mutation rather than a query because
 * it is an act with a volatile answer — a cached "cocok" from a minute ago is
 * exactly what an operator must not be shown.
 */
export function createVerifySubscriberMutation() {
  return createMutation(() => ({
    mutationFn: (phoneNumber: string) => subscriberApi.verify(phoneNumber),
  }));
}
