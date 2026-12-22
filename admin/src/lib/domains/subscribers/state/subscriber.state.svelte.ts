import {
  DEFAULT_SUBSCRIBER_PAGE_SIZE,
  type AdminSubscriberFilter,
} from '../schemas/subscriber.schema';

/** One submitted search: what the filter form reports and this state keeps. */
export interface SubscriberSearch {
  phoneNumber: string;
  expiresFrom: string;
  expiresTo: string;
}

/**
 * UI-only state: the search the operator has *submitted*, which is what the query
 * keys on. The form keeps its own draft inputs, so typing a Phone Number does not
 * fire a request per keystroke; only "Cari" changes this state.
 */
export class SubscriberFilterState {
  phoneNumber = $state('');
  expiresFrom = $state('');
  expiresTo = $state('');
  page = $state(1);
  pageSize = $state(DEFAULT_SUBSCRIBER_PAGE_SIZE);

  /** The submitted search, as the domain's API expects it. */
  get filter(): AdminSubscriberFilter {
    return {
      phone_number: this.phoneNumber || undefined,
      expires_from: this.expiresFrom || undefined,
      expires_to: this.expiresTo || undefined,
      page: this.page,
      page_size: this.pageSize,
    };
  }

  /** Whether this search is already the applied one (page aside). */
  matches(search: SubscriberSearch): boolean {
    return (
      this.phoneNumber === search.phoneNumber.trim() &&
      this.expiresFrom === search.expiresFrom &&
      this.expiresTo === search.expiresTo
    );
  }

  /** Adopt a new search; a changed filter always starts at the first page. */
  apply(search: SubscriberSearch): void {
    this.phoneNumber = search.phoneNumber.trim();
    this.expiresFrom = search.expiresFrom;
    this.expiresTo = search.expiresTo;
    this.page = 1;
  }

  reset(): void {
    this.phoneNumber = '';
    this.expiresFrom = '';
    this.expiresTo = '';
    this.page = 1;
  }

  goToPage(page: number): void {
    this.page = Math.max(1, page);
  }
}

/** One instance per screen, so two mounted lists never share a search. */
export function createSubscriberFilterState(): SubscriberFilterState {
  return new SubscriberFilterState();
}
