<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import EmptyState from '$lib/components/shared/EmptyState.svelte';

  import SubscriberFilters from './SubscriberFilters.svelte';
  import SubscriberList from './SubscriberList.svelte';
  import {
    createAdminSubscriberListQuery,
    createVerifySubscriberMutation,
  } from '../queries/subscriber.queries';
  import {
    SUBSCRIBER_SOURCE_DETAIL,
    SUBSCRIBER_SOURCE_NOTE,
    type SubscriberVerificationResult,
  } from '../schemas/subscriber.schema';
  import {
    createSubscriberFilterState,
    type SubscriberSearch,
  } from '../state/subscriber.state.svelte';

  /**
   * The subscriber screen: one query for the page, one mutation for "verify this one
   * against FreeRADIUS", and the three states a list must handle (loading, error,
   * empty). It owns all of that so the route stays a thin adapter.
   */
  const filters = createSubscriberFilterState();
  const query = createAdminSubscriberListQuery(() => filters.filter);
  const verify = createVerifySubscriberMutation();

  let verifying = $state<string | null>(null);
  let result = $state<SubscriberVerificationResult | null>(null);

  const page = $derived(query.data?.page ?? filters.page);
  const pageSize = $derived(query.data?.page_size ?? filters.pageSize);
  const total = $derived(query.data?.total_count ?? 0);
  const rowCount = $derived(query.data?.data.length ?? 0);
  const firstRow = $derived(rowCount === 0 ? 0 : (page - 1) * pageSize + 1);
  const lastRow = $derived(firstRow + rowCount - 1);
  const hasMore = $derived(rowCount > 0 && lastRow < total);
  const filtered = $derived(
    Boolean(filters.phoneNumber || filters.expiresFrom || filters.expiresTo),
  );

  function applySearch(search: SubscriberSearch) {
    // Pressing "Cari" on the search already on screen must still refresh: Svelte
    // skips an equal assignment, so the query key would not change and the cached
    // page would be served without a request.
    const unchanged = filters.page === 1 && filters.matches(search);
    filters.apply(search);
    if (unchanged) {
      void query.refetch();
    }
  }

  function verifySubscriber(phoneNumber: string) {
    verifying = phoneNumber;
    result = null;

    verify.mutate(phoneNumber, {
      onSuccess: (response) => {
        verifying = null;
        result = {
          phoneNumber,
          kind: response.data.match ? 'match' : 'mismatch',
          appExpiry: response.data.app_expiry,
          freeradiusExpiry: response.data.freeradius_expiry,
        };
      },
      onError: (error: Error & { status?: number }) => {
        verifying = null;
        // A 503 is the panel's own sentence for "FreeRADIUS did not answer", and it
        // must not read like a mismatch.
        result = {
          phoneNumber,
          kind: error.status === 503 ? 'unavailable' : 'failed',
          appExpiry: null,
          freeradiusExpiry: null,
          message: error.message,
        };
      },
    });
  }
</script>

<div class="space-y-4">
  <div class="space-y-1">
    <p class="text-sm">
      <span class="font-medium">Daftar ini disusun {SUBSCRIBER_SOURCE_NOTE}.</span>
    </p>
    <p class="text-muted-foreground text-xs">{SUBSCRIBER_SOURCE_DETAIL}</p>
  </div>

  <SubscriberFilters
    phoneNumber={filters.phoneNumber}
    expiresFrom={filters.expiresFrom}
    expiresTo={filters.expiresTo}
    busy={query.isFetching}
    onApply={applySearch}
    onReset={() => filters.reset()}
  />

  {#if query.isPending}
    <div class="space-y-2" role="status" aria-live="polite">
      <span class="sr-only">Memuat daftar pengguna aktif</span>
      {#each [0, 1, 2, 3, 4] as row (row)}
        <div class="bg-muted h-11 animate-pulse rounded-md"></div>
      {/each}
    </div>
  {:else if query.isError}
    <div class="space-y-3" role="alert">
      <p class="text-sm">{query.error?.message ?? 'Daftar pengguna aktif tidak dapat dimuat.'}</p>
      <Button variant="outline" onclick={() => query.refetch()}>Coba lagi</Button>
    </div>
  {:else if query.data}
    {#if rowCount === 0}
      <EmptyState
        title={filtered ? 'Tidak ada pengguna yang cocok' : 'Belum ada pengguna aktif'}
        description={filtered
          ? 'Ubah atau kosongkan filter untuk melihat daftar yang lebih luas.'
          : 'Pengguna muncul di sini setelah Transaksinya selesai diprovisioning.'}
      />
    {:else}
      <SubscriberList
        subscribers={query.data.data}
        {verifying}
        {result}
        onVerify={verifySubscriber}
      />
    {/if}

    {#if rowCount > 0 || page > 1}
      <div class="flex flex-wrap items-center justify-between gap-3 text-sm">
        {#if rowCount > 0}
          <p class="text-muted-foreground">
            Menampilkan {firstRow}–{lastRow} dari {total} pengguna
          </p>
        {:else}
          <p class="text-muted-foreground">
            Halaman ini kosong; hasilnya ada di halaman sebelumnya.
          </p>
        {/if}
        <div class="flex gap-2">
          <Button
            variant="outline"
            disabled={page <= 1 || query.isFetching}
            onclick={() => filters.goToPage(page - 1)}
          >
            Sebelumnya
          </Button>
          <Button
            variant="outline"
            disabled={!hasMore || query.isFetching}
            onclick={() => filters.goToPage(page + 1)}
          >
            Berikutnya
          </Button>
        </div>
      </div>
    {/if}
  {/if}
</div>
