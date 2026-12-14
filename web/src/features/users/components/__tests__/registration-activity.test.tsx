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

import type { User } from '../../types'
import { UsersPrimaryButtons } from '../users-primary-buttons'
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

async function renderUsers(
  initialEntry: string,
  mobile = false,
  options?: { row?: Partial<User>; viewerRole?: number }
) {
  const matchMedia = window.matchMedia.bind(window)
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
    const result = matchMedia(query)
    return {
      ...result,
      matches: query === '(max-width: 640px)' ? mobile : result.matches,
    }
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'admin',
    role: options?.viewerRole ?? 100,
  })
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
            ...options?.row,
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
          <UsersPrimaryButtons />
          <UsersTable />
        </UsersProvider>
      </TooltipProvider>
    ),
  })
  const authSettings = createRoute({
    getParentRoute: () => auth,
    path: 'system-settings/auth/$section',
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([users, authSettings])]),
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
  expect(screen.queryByText('IP blocked')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /^Blocked login IPs/ })
  ).not.toBeInTheDocument()
})

it('marks only the IP confirmed as blocked without changing the user status', async () => {
  await renderUsers('/users/', false, {
    row: { registration_ip_blocked: true, last_login_ip_blocked: false },
  })

  const registration = screen.getByRole('cell', {
    name: /2001:db8:0:1:2:3:4:5/,
  })
  const lastLogin = screen.getByRole('cell', {
    name: 'Filter by last login IP 198.51.100.15',
  })
  expect(within(registration).getByText('IP blocked')).toBeVisible()
  expect(within(lastLogin).queryByText('IP blocked')).not.toBeInTheDocument()
  expect(screen.getByRole('cell', { name: 'Enabled' })).toBeVisible()
})

it.each([false, true])(
  'opens the blocked login IP history from the user row (mobile: %s)',
  async (mobile) => {
    const user = userEvent.setup()
    await renderUsers('/users/', mobile, {
      row: {
        last_login_ip_blocked: true,
        blocked_login_ips: [
          { ip: '198.51.100.15', last_login_at: 1778000000 },
          { ip: '203.0.113.22', last_login_at: 1777900000 },
        ],
      },
    })
    expect(screen.getByText('IP blocked')).toBeVisible()
    const trigger = screen.getByRole('button', {
      name: 'Blocked login IPs (2)',
    })
    trigger.focus()
    await user.keyboard('{Enter}')

    const detail = screen.getByRole('dialog', { name: 'Blocked login IPs' })
    expect(detail).toHaveAccessibleDescription(
      /An enabled account can still use other IP addresses/
    )
    expect(within(detail).getByText('Enabled')).toBeVisible()
    expect(
      within(detail).getByText(
        /no successful top-up since registration and a successful sign-in/
      )
    ).toBeVisible()
    const history = within(detail).getByRole('region', {
      name: 'Blocked login IPs',
    })
    expect(history).toHaveClass('max-h-72', 'overflow-auto')
    const [, latest, older] = within(history).getAllByRole('row')
    expect(
      within(latest).getByRole('link', {
        name: 'Filter by historical login IP 198.51.100.15',
      })
    ).toBeVisible()
    expect(
      within(latest).getByRole('cell', {
        name: /^2026-05-0[56] \d{2}:\d{2}:\d{2}$/,
      })
    ).toBeVisible()
    expect(
      within(older).getByRole('link', {
        name: 'Filter by historical login IP 203.0.113.22',
      })
    ).toBeVisible()

    await user.keyboard('{Escape}')
    expect(
      screen.queryByRole('dialog', { name: 'Blocked login IPs' })
    ).not.toBeInTheDocument()
    expect(trigger).toHaveFocus()
  }
)

it('shows the current disabled status and explains that it applies across IPs', async () => {
  const user = userEvent.setup()
  await renderUsers('/users/', false, {
    row: {
      status: 2,
      blocked_login_ips: [{ ip: '198.51.100.15', last_login_at: 1778000000 }],
    },
  })
  await user.click(
    screen.getByRole('button', { name: 'Blocked login IPs (1)' })
  )

  const detail = await screen.findByRole('dialog', {
    name: 'Blocked login IPs',
  })
  expect(within(detail).getByText('Disabled')).toBeVisible()
  expect(detail).toHaveAccessibleDescription(
    /A disabled account cannot access the service from any IP address/
  )
})

it('links root users to IP blacklist settings from the page actions', async () => {
  await renderUsers('/users/', false, { viewerRole: 100 })

  expect(screen.getByRole('link', { name: 'IP blacklist' })).toHaveAttribute(
    'href',
    '/system-settings/auth/basic-auth'
  )
  expect(screen.getByRole('button', { name: 'Detect and block' })).toBeVisible()
})

it('omits the IP blacklist settings shortcut for non-root administrators', async () => {
  await renderUsers('/users/', false, { viewerRole: 10 })

  expect(
    screen.queryByRole('link', { name: 'IP blacklist' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Detect and block' })
  ).not.toBeInTheDocument()
})
