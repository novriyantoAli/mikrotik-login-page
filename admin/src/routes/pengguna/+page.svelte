<script lang="ts">
  import PageHeader from '$lib/components/shared/PageHeader.svelte';
  import { SubscriberManagement } from '$lib/domains/subscribers';
</script>

<svelte:head>
  <title>Pengguna Aktif — Panel Admin</title>
</svelte:head>

<div class="space-y-6">
  <PageHeader
    title="Pengguna Aktif"
    description="Daftar pengguna menurut catatan pembelian aplikasi, dengan verifikasi per baris ke FreeRADIUS. Akun yang dibuat langsung di FreeRADIUS tidak muncul di daftar ini."
  />

  <SubscriberManagement />
</div>
