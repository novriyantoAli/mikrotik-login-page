/**
 * Public surface of the subscribers domain. Other domains and routes import only
 * from here, never from schemas/, api/, queries/ or components/ directly. The state
 * factory is exported so a screen (or a test) creates one instance per mount; no
 * applied filter is shared through this barrel.
 */
export { default as SubscriberFilters } from './components/SubscriberFilters.svelte';
export { default as SubscriberList } from './components/SubscriberList.svelte';
export { default as SubscriberManagement } from './components/SubscriberManagement.svelte';
export {
  createAdminSubscriberListQuery,
  createVerifySubscriberMutation,
  subscriberKeys,
} from './queries/subscriber.queries';
export {
  SubscriberFilterState,
  createSubscriberFilterState,
} from './state/subscriber.state.svelte';
export type { SubscriberSearch } from './state/subscriber.state.svelte';
// The panel's clock lives in the shared util: this list formats an instant the same
// way the Transaction list does.
export { PANEL_TIME_ZONE, formatDateTimeWIB as formatDateTime } from '$lib/utils';
export {
  AdminSubscriberFilterSchema,
  AdminSubscriberListResponseSchema,
  AdminSubscriberSchema,
  AdminSubscriberVerificationSchema,
  DEFAULT_SUBSCRIBER_PAGE_SIZE,
  MAX_SUBSCRIBER_PAGE_SIZE,
  SUBSCRIBER_SOURCE_DETAIL,
  SUBSCRIBER_SOURCE_NOTE,
  SUBSCRIBER_STATES,
  SubscriberStateSchema,
  formatPrice,
  subscriberStateLabels,
  toQueryParams,
} from './schemas/subscriber.schema';
export type {
  AdminSubscriber,
  AdminSubscriberFilter,
  AdminSubscriberListResponse,
  AdminSubscriberVerification,
  SubscriberState,
  SubscriberVerificationResult,
} from './schemas/subscriber.schema';
