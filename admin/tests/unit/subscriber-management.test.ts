import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it } from 'vitest';

import SubscriberManagementFixture from '../support/SubscriberManagementFixture.svelte';
import { restoreApi, stubApiRoutes } from '../support/api';
import { loadContract } from '../support/contracts';

const subscriberPage = () => ({
  status: 200,
  data: loadContract('admin-subscribers.response.json'),
});

/** The screen's list request and its per-row verification, answered independently. */
function stubScreen(
  verify: Parameters<typeof stubApiRoutes>[0][number]['respond'],
  list: Parameters<typeof stubApiRoutes>[0][number]['respond'] = subscriberPage,
) {
  stubApiRoutes([
    { method: 'get', path: '/admin/subscribers', respond: list },
    { method: 'get', path: /^\/admin\/subscribers\/[^/]+\/verify$/, respond: verify },
  ]);
}

describe('SubscriberManagement', () => {
  afterEach(() => {
    restoreApi();
  });

  it('says where the list comes from, on the page and not only in a document', async () => {
    stubScreen(() => ({
      status: 200,
      data: loadContract('admin-subscriber-verify.response.json'),
    }));

    render(SubscriberManagementFixture);

    expect(await screen.findByText('6281234567890')).toBeInTheDocument();
    // The ticket's acceptance criterion: the boundary is printed for the operator,
    // beside the table as its source line.
    expect(screen.getAllByText(/menurut catatan pembelian aplikasi/i).length).toBeGreaterThan(0);
    expect(screen.getByText(/^Sumber:/)).toBeInTheDocument();
    expect(screen.getByText(/bukan dari FreeRADIUS/i)).toBeInTheDocument();
  });

  it('renders the aggregate: one row, its purchase count and the last Active Period', async () => {
    stubScreen(() => ({
      status: 200,
      data: loadContract('admin-subscriber-verify.response.json'),
    }));

    render(SubscriberManagementFixture);

    const table = within(await screen.findByRole('table'));
    expect(table.getByText('Paket Harian')).toBeInTheDocument();
    expect(table.getByText('3×')).toBeInTheDocument();
    expect(table.getByText('Hampir habis')).toBeInTheDocument();
    expect(screen.getByText('Menampilkan 1–1 dari 1 pengguna')).toBeInTheDocument();
  });

  it('shows both expiries when FreeRADIUS disagrees with the application', async () => {
    stubScreen(() => ({
      status: 200,
      data: loadContract('admin-subscriber-verify.response.json'),
    }));

    render(SubscriberManagementFixture);
    await screen.findByText('6281234567890');

    await fireEvent.click(screen.getByRole('button', { name: 'Verifikasi' }));

    expect(await screen.findByText('Tidak cocok dengan FreeRADIUS')).toBeInTheDocument();
    expect(screen.getByText('Menurut catatan aplikasi')).toBeInTheDocument();
    expect(screen.getByText('Menurut FreeRADIUS')).toBeInTheDocument();
  });

  it('confirms a match without pretending it is the same as being active', async () => {
    stubScreen(() => ({
      status: 200,
      data: {
        data: {
          app_expiry: '2026-10-24T08:00:00Z',
          freeradius_expiry: '2026-10-24T08:00:00Z',
          match: true,
        },
      },
    }));

    render(SubscriberManagementFixture);
    await screen.findByText('6281234567890');

    await fireEvent.click(screen.getByRole('button', { name: 'Verifikasi' }));

    expect(await screen.findByText('Cocok dengan FreeRADIUS')).toBeInTheDocument();
  });

  it('renders an unreadable FreeRADIUS as "tidak dapat diverifikasi", never as expired', async () => {
    stubScreen(() => ({
      status: 503,
      data: {
        error: {
          code: 'dependency_unavailable',
          message: 'Tidak dapat diverifikasi: FreeRADIUS tidak menjawab.',
        },
      },
    }));

    render(SubscriberManagementFixture);
    await screen.findByText('6281234567890');

    await fireEvent.click(screen.getByRole('button', { name: 'Verifikasi' }));

    expect(await screen.findByText('Tidak dapat diverifikasi')).toBeInTheDocument();
    // The row's own state is untouched: the outage says nothing about the buyer.
    expect(within(screen.getByRole('table')).getByText('Hampir habis')).toBeInTheDocument();
    expect(screen.queryByText('Kedaluwarsa')).not.toBeInTheDocument();
    expect(screen.getByText(/status akun tidak berubah/i)).toBeInTheDocument();
  });

  it('refuses a page that carries a credential instead of rendering it', async () => {
    const fixture = loadContract('admin-subscribers.response.json') as {
      data: Record<string, unknown>[];
    };
    stubScreen(
      () => ({ status: 200, data: loadContract('admin-subscriber-verify.response.json') }),
      () => ({
        status: 200,
        data: {
          data: [{ ...fixture.data[0], pin: '123456' }],
          total_count: 1,
          page: 1,
          page_size: 20,
        },
      }),
    );

    render(SubscriberManagementFixture);

    await waitFor(() => {
      expect(screen.queryByText('6281234567890')).not.toBeInTheDocument();
    });
    expect(screen.queryByText('123456')).not.toBeInTheDocument();
  });
});
