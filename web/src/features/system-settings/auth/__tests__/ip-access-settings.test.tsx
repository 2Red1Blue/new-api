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
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, onTestFinished, vi } from 'vitest'

import { api } from '@/lib/api'

import type { SystemOption } from '../../types'
import { AuthSettings } from '../index'

const invalidMessage =
  'Invalid IP blacklist. Enter IPv4 or IPv6 addresses separated by commas or whitespace.'

async function renderSettings(options: SystemOption[] = []) {
  const get = vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: { success: true, data: options },
  }))
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  onTestFinished(() => client.clear())
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const route = createRoute({
    getParentRoute: () => authenticated,
    path: 'system-settings/auth/$section',
    component: AuthSettings,
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([route])]),
    history: createMemoryHistory({
      initialEntries: ['/system-settings/auth/basic-auth'],
    }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return {
    get,
    put,
    field: await screen.findByRole('textbox', { name: 'Manual IP blacklist' }),
    save: screen.getByRole('button', { name: 'Save Changes' }),
  }
}

it('saves IPv4 and IPv6 addresses entered with commas, spaces and line breaks', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings()

  await user.type(field, '192.0.2.1, 2001:db8::1{Enter}198.51.100.2')
  await user.click(save)

  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'RegistrationIPBlacklist',
      value: '192.0.2.1,2001:db8::1,198.51.100.2',
    })
  )
})

it('loads the saved blacklist and clears it when the field is emptied', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings([
    { key: 'RegistrationIPBlacklist', value: '192.0.2.1,2001:db8::1' },
  ])
  expect(field).toHaveValue('192.0.2.1\n2001:db8::1')

  await user.clear(field)
  await user.click(save)

  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'RegistrationIPBlacklist',
      value: '',
    })
  )
})

it.each(['192.0.2.0/24', 'bad.example', '300.0.2.1', '[2001:db8::1]:443'])(
  'shows a field error for %s and leaves the saved blacklist untouched',
  async (invalidAddress) => {
    const user = userEvent.setup()
    const { put, field, save } = await renderSettings()
    await user.type(field, `192.0.2.1, ${invalidAddress.replaceAll('[', '[[')}`)
    await user.click(save)

    expect(await screen.findByText(invalidMessage)).toBeVisible()
    expect(field).toBeInvalid()
    expect(put).not.toHaveBeenCalled()
  }
)

it('shows a server validation failure beside the entered address list', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings()
  put.mockResolvedValue({
    data: { success: false, message_key: invalidMessage },
  })

  await user.type(field, '192.0.2.1')
  await user.click(save)

  await waitFor(() => expect(field).toBeInvalid())
  expect(field).toHaveValue('192.0.2.1')
})

it('loads the numeric defaults and shows an empty state when the status option is absent', async () => {
  const { get, field } = await renderSettings()

  expect(get).toHaveBeenCalledWith('/api/option/')
  expect(field).toHaveAccessibleDescription(
    /including API requests and requests from signed-in users/
  )
  expect(
    screen.getByRole('spinbutton', { name: 'Login IP account limit' })
  ).toHaveValue(5)
  expect(
    screen.getByRole('spinbutton', { name: 'Login IP window (hours)' })
  ).toHaveValue(720)
  expect(screen.getByText('No automatically blocked IPs.')).toBeVisible()
})

it('loads stored numeric options and saves zero to turn off new automatic blocks', async () => {
  const user = userEvent.setup()
  const { put, save } = await renderSettings([
    { key: 'LoginIPUserLimit', value: '6' },
    { key: 'LoginIPWindowHours', value: '168' },
  ])
  const limit = screen.getByRole('spinbutton', {
    name: 'Login IP account limit',
  })
  const window = screen.getByRole('spinbutton', {
    name: 'Login IP window (hours)',
  })
  expect(limit).toHaveValue(6)
  expect(window).toHaveValue(168)

  fireEvent.change(limit, { target: { value: '0' } })
  fireEvent.change(window, { target: { value: '1' } })
  await user.click(save)

  await waitFor(() => {
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'LoginIPUserLimit',
      value: 0,
    })
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'LoginIPWindowHours',
      value: 1,
    })
  })
  expect(put.mock.calls.map(([, request]) => request)).toEqual([
    { key: 'LoginIPUserLimit', value: 0 },
    { key: 'LoginIPWindowHours', value: 1 },
  ])
})

it.each([
  { oldLimit: 5, newLimit: 7, first: 'LoginIPUserLimit' },
  { oldLimit: 5, newLimit: 3, first: 'LoginIPWindowHours' },
  { oldLimit: 0, newLimit: 5, first: 'LoginIPWindowHours' },
])(
  'saves $first first when the limit changes from $oldLimit to $newLimit',
  async ({ oldLimit, newLimit, first }) => {
    const user = userEvent.setup()
    const { put, save } = await renderSettings([
      { key: 'LoginIPUserLimit', value: String(oldLimit) },
      { key: 'LoginIPWindowHours', value: '168' },
    ])
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Login IP account limit' }),
      {
        target: { value: String(newLimit) },
      }
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Login IP window (hours)' }),
      {
        target: { value: '720' },
      }
    )
    await user.click(save)

    await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
    expect(put).toHaveBeenNthCalledWith(
      1,
      '/api/option/',
      expect.objectContaining({ key: first })
    )
  }
)

it.each([
  { name: 'Login IP account limit', value: '1000001' },
  { name: 'Login IP account limit', value: '1.5' },
  { name: 'Login IP window (hours)', value: '0' },
  { name: 'Login IP window (hours)', value: '721' },
])(
  'rejects $value for $name before submitting the setting',
  async ({ name, value }) => {
    const user = userEvent.setup()
    const { put, save } = await renderSettings()
    const field = screen.getByRole('spinbutton', { name })
    fireEvent.change(field, { target: { value } })
    await user.click(save)

    await waitFor(() => expect(field).toBeInvalid())
    expect(put).not.toHaveBeenCalled()
  }
)

const blocked = JSON.stringify([
  { ip: '192.0.2.4', users: 6, blocked_at: 1778000000 },
])

it('loads block counts and times and only sends the selected IP after confirmation', async () => {
  const user = userEvent.setup()
  const options = [
    { key: 'LoginIPAutoBlocks', value: blocked },
    { key: 'RegistrationIPBlacklist', value: '192.0.2.4' },
  ]
  const { get, put } = await renderSettings(options)
  put.mockImplementation(async () => {
    get.mockResolvedValue({
      data: {
        success: true,
        data: [
          { key: 'LoginIPAutoBlocks', value: '[]' },
          { key: 'RegistrationIPBlacklist', value: '192.0.2.4' },
        ],
      },
    })
    return { data: { success: true } }
  })
  const row = screen.getByRole('row', { name: /192\.0\.2\.4/ })
  expect(within(row).getByRole('cell', { name: '6' })).toBeVisible()
  expect(
    within(row).getByRole('cell', { name: /^2026-05-0[56] / })
  ).toBeVisible()

  await user.click(
    within(row).getByRole('button', { name: 'Unblock 192.0.2.4' })
  )
  const confirm = await screen.findByRole('alertdialog', {
    name: 'Unblock 192.0.2.4?',
  })
  expect(
    within(confirm).getByText(/clears this IP address’s account count/)
  ).toBeVisible()
  expect(put).not.toHaveBeenCalled()
  await user.click(within(confirm).getByRole('button', { name: 'Unblock' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  expect(put).toHaveBeenCalledWith('/api/option/', {
    key: 'LoginIPUnblock',
    value: '192.0.2.4',
  })
  expect(await screen.findByText('No automatically blocked IPs.')).toBeVisible()
  expect(
    screen.getByRole('textbox', { name: 'Manual IP blacklist' })
  ).toHaveValue('192.0.2.4')
})

it('leaves a block in place when the operator cancels unblocking', async () => {
  const user = userEvent.setup()
  const { put } = await renderSettings([
    { key: 'LoginIPAutoBlocks', value: blocked },
  ])
  await user.click(screen.getByRole('button', { name: 'Unblock 192.0.2.4' }))
  await user.click(
    within(screen.getByRole('alertdialog')).getByRole('button', {
      name: 'Cancel',
    })
  )

  expect(screen.getByRole('row', { name: /192\.0\.2\.4/ })).toBeVisible()
  expect(put).not.toHaveBeenCalled()
})

it('reports invalid status data instead of showing a misleading empty list', async () => {
  await renderSettings([{ key: 'LoginIPAutoBlocks', value: 'not JSON' }])
  expect(screen.getByText('Could not read automatic IP blocks.')).toBeVisible()
  expect(
    screen.queryByText('No automatically blocked IPs.')
  ).not.toBeInTheDocument()
})

it('finds the requested IP in a long list without submitting policy settings', async () => {
  const user = userEvent.setup()
  const addresses = Array.from({ length: 191 }, (_, index) => ({
    ip: `192.0.2.${index + 1}`,
    users: 6,
    blocked_at: 1778000000,
  }))
  const { put } = await renderSettings([
    { key: 'LoginIPAutoBlocks', value: JSON.stringify(addresses) },
  ])
  const search = screen.getByRole('searchbox', {
    name: 'Search blocked IP addresses',
  })
  await user.type(search, '192.0.2.191{Enter}')

  const region = screen.getByRole('region', {
    name: 'Automatically blocked IPs',
  })
  expect(within(region).getAllByRole('row')).toHaveLength(2)
  expect(
    within(region).getByRole('cell', { name: '192.0.2.191' })
  ).toBeVisible()
  expect(put).not.toHaveBeenCalled()
})

const accountLinkageLabel = 'Disable accounts linked to blocked IPs'
const accountLinkageConfirmTitle = 'Enable account disabling for blocked IPs?'

it('starts with linkage disabled and cancels a combined draft without saving', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings()
  const toggle = screen.getByRole('switch', { name: accountLinkageLabel })
  expect(toggle).not.toBeChecked()

  await user.type(field, '192.0.2.4')
  await user.click(toggle)
  await user.click(save)

  const confirmation = await screen.findByRole('alertdialog', {
    name: accountLinkageConfirmTitle,
  })
  expect(confirmation).toHaveTextContent(
    /never successfully topped up since registration/
  )
  expect(confirmation).toHaveTextContent(
    /online payments, redemption codes, and credit added by an administrator/
  )
  expect(confirmation).toHaveTextContent(
    /Failed or incomplete top-ups do not count/
  )
  expect(put).not.toHaveBeenCalled()

  await user.click(within(confirmation).getByRole('button', { name: 'Cancel' }))

  expect(toggle).not.toBeChecked()
  expect(field).toHaveValue('192.0.2.4')
  expect(put).not.toHaveBeenCalled()
})

it('saves a confirmed enablement after the IP window, threshold and blacklist', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings()
  await user.type(field, '192.0.2.4')
  fireEvent.change(
    screen.getByRole('spinbutton', { name: 'Login IP window (hours)' }),
    {
      target: { value: '48' },
    }
  )
  fireEvent.change(
    screen.getByRole('spinbutton', { name: 'Login IP account limit' }),
    {
      target: { value: '3' },
    }
  )
  await user.click(screen.getByRole('switch', { name: accountLinkageLabel }))
  await user.click(save)

  const confirmation = await screen.findByRole('alertdialog', {
    name: accountLinkageConfirmTitle,
  })
  await user.click(
    within(confirmation).getByRole('button', {
      name: 'Enable and disable matching accounts',
    })
  )

  await waitFor(() => expect(put).toHaveBeenCalledTimes(4))
  expect(put.mock.calls.map(([, request]) => request)).toEqual([
    { key: 'LoginIPWindowHours', value: 48 },
    { key: 'LoginIPUserLimit', value: 3 },
    { key: 'RegistrationIPBlacklist', value: '192.0.2.4' },
    { key: 'DisableUsersOnIPBlockEnabled', value: true },
  ])
})

it('saves turning off the linkage before the IP policy changes', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings([
    { key: 'DisableUsersOnIPBlockEnabled', value: 'true' },
  ])
  const toggle = screen.getByRole('switch', { name: accountLinkageLabel })
  expect(toggle).toBeChecked()
  await user.type(field, '192.0.2.4')
  fireEvent.change(
    screen.getByRole('spinbutton', { name: 'Login IP account limit' }),
    {
      target: { value: '3' },
    }
  )
  await user.click(toggle)
  await user.click(save)

  await waitFor(() => expect(put).toHaveBeenCalledTimes(3))
  expect(put.mock.calls.map(([, request]) => request)).toEqual([
    { key: 'DisableUsersOnIPBlockEnabled', value: false },
    { key: 'LoginIPUserLimit', value: 3 },
    { key: 'RegistrationIPBlacklist', value: '192.0.2.4' },
  ])
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
})

it('does not enable the linkage if a preceding IP setting fails', async () => {
  const user = userEvent.setup()
  const { put, field, save } = await renderSettings()
  put.mockResolvedValue({
    data: { success: false, message_key: invalidMessage },
  })
  await user.type(field, '192.0.2.4')
  await user.click(screen.getByRole('switch', { name: accountLinkageLabel }))
  await user.click(save)

  const confirmation = await screen.findByRole('alertdialog', {
    name: accountLinkageConfirmTitle,
  })
  await user.click(
    within(confirmation).getByRole('button', {
      name: 'Enable and disable matching accounts',
    })
  )

  await waitFor(() => expect(field).toBeInvalid())
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/', {
    key: 'RegistrationIPBlacklist',
    value: '192.0.2.4',
  })
})
