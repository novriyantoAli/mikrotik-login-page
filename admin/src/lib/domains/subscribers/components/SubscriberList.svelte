<script lang="ts">
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';

  import { formatDateTimeWIB } from '$lib/utils';

  import {
    SUBSCRIBER_SOURCE_NOTE,
    formatPrice,
    subscriberStateLabels,
    type AdminSubscriber,
    type SubscriberState,
    type SubscriberVerificationResult,
  } from '../schemas/subscriber.schema';

  /**
   * The subscriber table plus the one verification panel that can be open at a time.
   * The query, the filters and the verification call belong to SubscriberManagement;
   * this component renders and decides which row's verification is showing.
   */
  let {
    subscribers,
    verifying = null,
    result = null,
    onVerify,
  }: {
    subscribers: AdminSubscriber[];
    verifying?: string | null;
    result?: SubscriberVerificationResult | null;
    onVerify: (phoneNumber: string) => void;
  } = $props();

  const stateVariants: Record<SubscriberState, 'default' | 'success' | 'destructive' | 'outline'> =
    {
      active: 'success',
      expiring: 'default',
      expired: 'outline',
    };

  const resultVariants: Record<
    SubscriberVerificationResult['kind'],
    'default' | 'success' | 'destructive' | 'outline'
  > = {
    match: 'success',
    mismatch: 'destructive',
    unavailable: 'destructive',
    failed: 'destructive',
  };

  const resultLabels: Record<SubscriberVerificationResult['kind'], string> = {
    match: 'Cocok dengan FreeRADIUS',
    mismatch: 'Tidak cocok dengan FreeRADIUS',
    unavailable: 'Tidak dapat diverifikasi',
    failed: 'Verifikasi gagal',
  };
</script>

<div class="space-y-2">
  <p class="text-muted-foreground text-xs">
    Sumber: {SUBSCRIBER_SOURCE_NOTE}.
  </p>

  <div class="overflow-x-auto rounded-lg border">
    <table class="w-full min-w-[56rem] text-left text-sm">
      <thead class="bg-muted/60 text-muted-foreground text-xs uppercase">
        <tr>
          <th class="px-3 py-2 font-medium">Phone Number</th>
          <th class="px-3 py-2 font-medium">Package terakhir</th>
          <th class="px-3 py-2 font-medium">Jumlah Transaksi</th>
          <th class="px-3 py-2 font-medium">State</th>
          <th class="px-3 py-2 font-medium">Berakhir (WIB)</th>
          <th class="px-3 py-2 font-medium">Transaksi terakhir (WIB)</th>
          <th class="px-3 py-2 font-medium">Verifikasi</th>
        </tr>
      </thead>
      <tbody class="divide-y">
        {#each subscribers as subscriber (subscriber.phone_number)}
          <tr>
            <td class="px-3 py-2 font-medium whitespace-nowrap">{subscriber.phone_number}</td>
            <td class="px-3 py-2">
              <div>{subscriber.package_name}</div>
              <div class="text-muted-foreground text-xs">{formatPrice(subscriber.amount_idr)}</div>
            </td>
            <td class="px-3 py-2">{subscriber.purchase_count}×</td>
            <td class="px-3 py-2">
              <Badge variant={stateVariants[subscriber.state]} size="sm">
                {subscriberStateLabels[subscriber.state]}
              </Badge>
            </td>
            <td class="px-3 py-2 whitespace-nowrap">
              {formatDateTimeWIB(subscriber.app_expires_at)}
            </td>
            <td class="px-3 py-2 whitespace-nowrap">
              {formatDateTimeWIB(subscriber.last_purchase_at)}
            </td>
            <td class="px-3 py-2">
              <Button
                variant="outline"
                disabled={verifying !== null}
                onclick={() => onVerify(subscriber.phone_number)}
              >
                {verifying === subscriber.phone_number ? 'Memeriksa…' : 'Verifikasi'}
              </Button>
            </td>
          </tr>

          {#if result && result.phoneNumber === subscriber.phone_number}
            <tr class="bg-muted/30">
              <td class="px-3 py-3" colspan="7">
                <div class="space-y-1 text-sm" role="status" aria-live="polite">
                  <Badge variant={resultVariants[result.kind]} size="sm">
                    {resultLabels[result.kind]}
                  </Badge>

                  {#if result.kind === 'unavailable'}
                    <p class="text-muted-foreground">
                      {result.message ?? 'Tidak dapat diverifikasi: FreeRADIUS tidak menjawab.'}
                      Catatan aplikasi tetap seperti di atas; status akun tidak berubah.
                    </p>
                  {:else if result.kind === 'failed'}
                    <p class="text-muted-foreground">
                      {result.message ?? 'Verifikasi tidak dapat diselesaikan.'}
                    </p>
                  {:else}
                    <dl class="text-muted-foreground grid gap-1 text-xs sm:grid-cols-2">
                      <div>
                        <dt class="font-medium">Menurut catatan aplikasi</dt>
                        <dd>
                          {result.appExpiry ? formatDateTimeWIB(result.appExpiry) : 'Tidak ada'}
                        </dd>
                      </div>
                      <div>
                        <dt class="font-medium">Menurut FreeRADIUS</dt>
                        <dd>
                          {result.freeradiusExpiry
                            ? formatDateTimeWIB(result.freeradiusExpiry)
                            : 'Tidak ada'}
                        </dd>
                      </div>
                    </dl>
                  {/if}
                </div>
              </td>
            </tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
</div>
