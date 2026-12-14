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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, onTestFinished, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { Route as UsersRoute } from '@/routes/_authenticated/users/index'
import { useAuthStore } from '@/stores/auth-store'

import { UsersProvider } from '../users-provider'
import { UsersTable } from '../users-table'

const userFields = {
  id: 2,
  username: 'new-account',
  display_name: '',
  role: 1,
  status: 1,
  quota: 0,
  used_quota: 0,
  request_count: 0,
  group: 'default',
}

async function renderUsers(initialEntry: string, mobile = false) {
  const matchMedia = window.matchMedia.bind(window)
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
    const result = matchMedia(query)
    return {
      ...result,
      matches: query === '(max-width: 640px)' ? mobile : result.matches,
    }
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    const items = url.startsWith('/api/user/search')
      ? [{ ...userFields, last_login_ip: '198.51.100.15' }]
      : [
          {
            ...userFields,
            email: 'account@example.test',
            registration_ip: '2001:db8:0:1:2:3:4:5',
            last_login_ip: '198.51.100.15',
            rapid_token_setup: true,
          },
        ]
    return { data: { success: true, data: { items, total: 1 } } }
  })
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
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  onTestFinished(() => {
    client.clear()
    useAuthStore.getState().auth.reset()
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByText('new-account')
  return get
}

it.each([false, true])(
  'shows registration evidence and explains the flagged behavior in the user list (mobile: %s)',
  async (mobile) => {
    const user = userEvent.setup()
    await renderUsers('/users/', mobile)

    expect(screen.getByText('account@example.test')).toBeVisible()
    expect(screen.getByText('2001:db8:0:1:2:3:4:5')).toBeVisible()
    expect(screen.getByText('198.51.100.15')).toBeVisible()
    expect(screen.getByText('Registration IP')).toBeVisible()
    expect(screen.getByText('Last login IP')).toBeVisible()
    expect(screen.getByText('Rapid token setup')).toBeVisible()

    const explanation = screen.getByRole('button', {
      name: 'About rapid token setup',
    })
    explanation.focus()
    await user.keyboard('{Enter}')
    const detail = screen.getByRole('dialog', {
      name: 'About rapid token setup',
    })
    expect(
      within(detail).getByText(/within 10 seconds of registration/)
    ).toBeVisible()
    expect(within(detail).getByText(/for manual review/)).toBeVisible()
  }
)

it('shows missing registration data as unknown in search results even when a login IP is known', async () => {
  const get = await renderUsers('/users/?filter=new-account', true)

  expect(get).toHaveBeenCalledWith(
    expect.stringMatching(/^\/api\/user\/search\?/)
  )
  expect(screen.getAllByText('Unknown')).toHaveLength(2)
  expect(screen.getAllByText('198.51.100.15')).toHaveLength(1)
  expect(screen.queryByText('Rapid token setup')).not.toBeInTheDocument()
})
