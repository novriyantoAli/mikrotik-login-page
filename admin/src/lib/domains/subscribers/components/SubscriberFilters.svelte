<script lang="ts">
  import { untrack } from 'svelte';

  import { Button } from '$lib/components/ui/button';

  /**
   * The subscriber search form. It holds its own draft inputs and only reports a
   * submitted search, so the query behind it does not refire per keystroke. The day
   * bounds name the Active Period end the operator read in the list, not the purchase
   * date.
   */
  let {
    phoneNumber = '',
    expiresFrom = '',
    expiresTo = '',
    busy = false,
    onApply,
    onReset,
  }: {
    phoneNumber?: string;
    expiresFrom?: string;
    expiresTo?: string;
    busy?: boolean;
    onApply: (search: { phoneNumber: string; expiresFrom: string; expiresTo: string }) => void;
    onReset: () => void;
  } = $props();

  // Drafts: seeded once from the applied search, so remounting the screen shows what
  // is actually being filtered. `untrack` says that on purpose: a later change to the
  // submitted search must not overwrite what the operator is typing.
  let draftPhone = $state(untrack(() => phoneNumber));
  let draftFrom = $state(untrack(() => expiresFrom));
  let draftTo = $state(untrack(() => expiresTo));

  function submit(event: SubmitEvent) {
    event.preventDefault();
    onApply({ phoneNumber: draftPhone, expiresFrom: draftFrom, expiresTo: draftTo });
  }

  function clear() {
    draftPhone = '';
    draftFrom = '';
    draftTo = '';
    onReset();
  }
</script>

<form class="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-4" onsubmit={submit}>
  <label class="space-y-1 text-sm">
    <span class="text-muted-foreground block text-xs font-medium">Phone Number</span>
    <input
      bind:value={draftPhone}
      class="border-input bg-background w-full rounded-md border px-3 py-2"
      name="phone_number"
      inputmode="tel"
      placeholder="0812… atau 62812…"
      autocomplete="off"
    />
  </label>

  <label class="space-y-1 text-sm">
    <span class="text-muted-foreground block text-xs font-medium">Berakhir dari tanggal</span>
    <input
      bind:value={draftFrom}
      class="border-input bg-background w-full rounded-md border px-3 py-2"
      name="expires_from"
      type="date"
    />
  </label>

  <label class="space-y-1 text-sm">
    <span class="text-muted-foreground block text-xs font-medium">Berakhir sampai tanggal</span>
    <input
      bind:value={draftTo}
      class="border-input bg-background w-full rounded-md border px-3 py-2"
      name="expires_to"
      type="date"
    />
  </label>

  <div class="flex gap-2">
    <Button type="submit" disabled={busy}>{busy ? 'Mencari…' : 'Cari'}</Button>
    <Button type="button" variant="outline" disabled={busy} onclick={clear}>Reset</Button>
  </div>
</form>
