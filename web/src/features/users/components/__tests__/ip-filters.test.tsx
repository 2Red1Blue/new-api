/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, onTestFinished, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as UsersRoute } from '@/routes/_authenticated/users/index'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { UsersProvider } from '../users-provider'
import { UsersTable } from '../users-table'

const rootUser: AuthUser = {
  id: 1,
  username: 'operator',
  role: ROLE.SUPER_ADMIN,
}
const administrator: AuthUser = { ...rootUser, role: ROLE.ADMIN }
const userRecord = {
  id: 12,
  username: 'filtered-user',
  display_name: '',
  role: 1,
  status: 1,
  quota: 0,
  used_quota: 0,
  request_count: 0,
  group: 'premium',
  registration_ip: '192.0.2.1',
  last_login_ip: '2001:db8::2',
  blocked_login_ips: [{ ip: '203.0.113.76', last_login_at: 1778000000 }],
}

async function renderUsers(
  entry: string,
  options?: { mobile?: boolean; user?: AuthUser }
) {
  const matchMedia = window.matchMedia.bind(window)
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...matchMedia(query),
    matches:
      query === '(max-width: 640px)'
        ? Boolean(options?.mobile)
        : matchMedia(query).matches,
  }))
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  useAuthStore.getState().auth.setUser(options?.user ?? rootUser)
  const get = vi
    .spyOn(api, 'get')
    .mockImplementation(async (url) =>
      url === '/api/group/'
        ? { data: { success: true, data: ['premium'] } }
        : { data: { success: true, data: { items: [userRecord], total: 160 } } }
    )
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const users = createRoute({
    getParentRoute: () => auth,
    path: 'users/',
    validateSearch: UsersRoute.options.validateSearch,
    component: () => (
      <TooltipProvider>
        <UsersProvider>
          <UsersTable />
        </UsersProvider>
      </TooltipProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([users])]),
    history: createMemoryHistory({ initialEntries: [entry] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  onTestFinished(() => {
    client.clear()
    useAuthStore.getState().auth.reset()
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByText('filtered-user')
  return { get, router }
}

function lastSearchRequest(
  get: Awaited<ReturnType<typeof renderUsers>>['get']
) {
  const request = [...get.mock.calls]
    .reverse()
    .find(([url]) => url.startsWith('/api/user/search?'))
  const url = request?.[0]
  return url
    ? Object.fromEntries(new URLSearchParams(url.split('?')[1]))
    : undefined
}

async function openIPFilters(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: /^IP filters/ }))
  return screen.findByRole('dialog', { name: 'IP filters' })
}

it('applies both IPs using historical logins and resets the page without changing other filters', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderUsers(
    '/users/?page=4&pageSize=20&filter=alice&group=%5B%22premium%22%5D'
  )
  expect(lastSearchRequest(get)).toMatchObject({ p: '4', page_size: '20' })
  const dialog = await openIPFilters(user)
  await user.type(
    within(dialog).getByRole('textbox', { name: 'Registration IP' }),
    '192.0.2.10'
  )
  await user.type(
    within(dialog).getByRole('textbox', { name: 'Login IP' }),
    '2001:db8::10'
  )
  await user.click(
    within(dialog).getByRole('button', { name: 'Apply Filters' })
  )

  await waitFor(() =>
    expect(lastSearchRequest(get)).toMatchObject({
      p: '1',
      page_size: '20',
      keyword: 'alice',
      group: 'premium',
      registration_ip: '192.0.2.10',
      login_ip: '2001:db8::10',
    })
  )
  expect(lastSearchRequest(get)).not.toHaveProperty('last_login_ip')
  expect(router.state.location.search).toMatchObject({
    registration_ip: '192.0.2.10',
    login_ip: '2001:db8::10',
    pageSize: 20,
  })
  expect(router.state.location.search.page).toBeUndefined()
  expect(screen.getByRole('button', { name: 'IP filters (2)' })).toBeVisible()
})

it('uses only the latest login IP parameter on mobile and can clear the filter', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderUsers('/users/?page=4&pageSize=20', {
    mobile: true,
  })
  const dialog = await openIPFilters(user)
  await user.type(
    within(dialog).getByRole('textbox', { name: 'Login IP' }),
    '198.51.100.42'
  )
  await user.click(
    within(dialog).getByRole('checkbox', { name: 'Only the most recent login' })
  )
  await user.click(
    within(dialog).getByRole('button', { name: 'Apply Filters' })
  )

  await waitFor(() =>
    expect(lastSearchRequest(get)).toMatchObject({
      p: '1',
      page_size: '20',
      last_login_ip: '198.51.100.42',
    })
  )
  expect(lastSearchRequest(get)).not.toHaveProperty('login_ip')
  expect(router.state.location.search.last_login_ip).toBe('198.51.100.42')

  const reopened = await openIPFilters(user)
  expect(
    within(reopened).getByRole('checkbox', {
      name: 'Only the most recent login',
    })
  ).toBeChecked()
  expect(
    within(reopened).getByRole('textbox', { name: 'Login IP' })
  ).toHaveValue('198.51.100.42')
  await user.click(
    within(reopened).getByRole('button', { name: 'Clear IP filters' })
  )

  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith('/api/user/', {
      params: expect.objectContaining({ p: 1, page_size: 20 }),
    })
  )
  expect(router.state.location.search.last_login_ip).toBeUndefined()
  expect(router.state.location.search.pageSize).toBe(20)
})

it('loads IP filters from the URL for administrators with audit read permission', async () => {
  const { get } = await renderUsers(
    '/users/?page=4&registration_ip=192.0.2.10&login_ip=2001%3Adb8%3A%3A10',
    {
      user: {
        ...administrator,
        permissions: { admin_permissions: { audit: { read: true } } },
      },
    }
  )

  expect(screen.getByRole('button', { name: 'IP filters (2)' })).toBeVisible()
  expect(lastSearchRequest(get)).toMatchObject({
    p: '4',
    registration_ip: '192.0.2.10',
    login_ip: '2001:db8::10',
  })
})

it('hides IP controls and does not send a deep-linked filter without audit permission', async () => {
  const { get } = await renderUsers('/users/?login_ip=198.51.100.42', {
    user: administrator,
  })

  expect(
    screen.queryByRole('button', { name: /^IP filters/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('link', { name: /^Filter by .*IP/ })
  ).not.toBeInTheDocument()
  expect(lastSearchRequest(get)).toBeUndefined()
})

it.each(['192.0.2.1/24', '2001:db8:', '192.0.2.1,192.0.2.2'])(
  'rejects %s before applying a search',
  async (address) => {
    const user = userEvent.setup()
    const { get } = await renderUsers('/users/')
    const dialog = await openIPFilters(user)
    const input = within(dialog).getByRole('textbox', {
      name: 'Registration IP',
    })
    await user.type(input, address)
    await user.click(
      within(dialog).getByRole('button', { name: 'Apply Filters' })
    )

    expect(
      await within(dialog).findByText('Enter a valid IPv4 or IPv6 address.')
    ).toBeVisible()
    expect(input).toBeInvalid()
    expect(lastSearchRequest(get)).toBeUndefined()
  }
)

it('uses the clicked registration IP as a quick filter alongside the current login filter', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderUsers(
    '/users/?page=4&pageSize=20&login_ip=198.51.100.42'
  )
  await user.click(
    screen.getByRole('link', { name: 'Filter by registration IP 192.0.2.1' })
  )

  await waitFor(() =>
    expect(lastSearchRequest(get)).toMatchObject({
      p: '1',
      page_size: '20',
      login_ip: '198.51.100.42',
      registration_ip: '192.0.2.1',
    })
  )
  expect(router.state.location.search.page).toBeUndefined()
})

it('switches the blocked-IP dialog link to historical login while preserving other filters', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderUsers(
    '/users/?page=4&pageSize=20&last_login_ip=198.51.100.42&registration_ip=192.0.2.10&filter=alice'
  )
  await user.click(
    screen.getByRole('button', { name: 'Blocked login IPs (1)' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Blocked login IPs',
  })
  await user.click(
    within(dialog).getByRole('link', {
      name: 'Filter by historical login IP 203.0.113.76',
    })
  )

  await waitFor(() =>
    expect(lastSearchRequest(get)).toMatchObject({
      p: '1',
      page_size: '20',
      login_ip: '203.0.113.76',
      registration_ip: '192.0.2.10',
      keyword: 'alice',
    })
  )
  expect(lastSearchRequest(get)).not.toHaveProperty('last_login_ip')
  expect(router.state.location.search.last_login_ip).toBeUndefined()
  expect(
    screen.queryByRole('dialog', { name: 'Blocked login IPs' })
  ).not.toBeInTheDocument()
})

it('keeps historical IP rows read-only if the operator lacks audit permission', async () => {
  const user = userEvent.setup()
  await renderUsers('/users/', { user: administrator })
  await user.click(
    screen.getByRole('button', { name: 'Blocked login IPs (1)' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Blocked login IPs',
  })
  expect(within(dialog).getByText('203.0.113.76')).toBeVisible()
  expect(
    within(dialog).queryByRole('link', {
      name: /Filter by historical login IP/,
    })
  ).not.toBeInTheDocument()
})
