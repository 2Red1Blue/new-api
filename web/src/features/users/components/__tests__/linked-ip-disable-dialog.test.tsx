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

import { api } from '@/lib/api'

import type { LinkedIPDisablePreview } from '../../types'
import { LinkedIPDisableDialog } from '../linked-ip-disable-dialog'

const endpoint = '/api/system-task/linked-ip-disable'
const taskEndpoint = '/api/system-task/linked-1'
const stats = {
  window_hours: 720,
  user_limit: 5,
  linked_enabled: true,
  new_ip_count: 2,
  blocked_ip_count: 13,
  matched: 2200,
  recharged: 12,
  disabled: 2188,
}
const preview = { ...stats, preview_id: 'signed-preview-1' }
const task = {
  id: 1,
  task_id: 'linked-1',
  type: 'linked_ip_disable',
  status: 'pending',
  payload: { operator_id: 1, preview },
  created_at: 1778000000,
  updated_at: 1778000000,
}

function renderDialog(snapshot: LinkedIPDisablePreview = preview) {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: snapshot },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: task },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  onTestFinished(() => client.clear())
  const root = createRootRoute({ component: LinkedIPDisableDialog })
  const settings = createRoute({
    getParentRoute: () => root,
    path: 'system-settings/auth/$section',
  })
  const router = createRouter({
    routeTree: root.addChildren([settings]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { client, get, post }
}

async function openPreview(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('button', { name: 'Detect and block' })
  )
  return screen.findByRole('dialog', { name: 'Detect and block' })
}

it('shows the whole-site preview and cancels without writing', async () => {
  const user = userEvent.setup()
  const { get, post } = renderDialog()
  const dialog = await openPreview(user)

  expect(
    await within(dialog).findByText('Accounts expected to be disabled')
  ).toBeVisible()
  expect(within(dialog).getByText('2,188')).toBeVisible()
  expect(
    within(dialog).getByText('Enabled accounts in this scan')
  ).toBeVisible()
  expect(
    within(dialog).getByText(
      'Total unique IPs on the blacklist after detection'
    )
  ).toBeVisible()
  expect(dialog).toHaveAccessibleDescription(/across the entire site/)
  expect(get).toHaveBeenCalledWith(
    `${endpoint}/preview`,
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )

  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

  expect(post).not.toHaveBeenCalled()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it.each([
  { ...stats, user_limit: 0 },
  { ...stats, linked_enabled: false },
])(
  'shows configuration guidance when detection is disabled ($user_limit, $linked_enabled)',
  async (disabledPreview) => {
    const user = userEvent.setup()
    const { post } = renderDialog(disabledPreview)
    const dialog = await openPreview(user)

    expect(
      await within(dialog).findByText(
        'Enable IP blocking and linked account disabling before running detection.'
      )
    ).toBeVisible()
    expect(
      within(dialog).getByRole('link', { name: 'Basic Authentication' })
    ).toHaveAttribute('href', '/system-settings/auth/basic-auth')
    expect(
      within(dialog).getByRole('button', { name: 'Confirm and block' })
    ).toBeDisabled()
    expect(post).not.toHaveBeenCalled()
  }
)

it('submits the untouched preview once, polls and refreshes the affected counts', async () => {
  const user = userEvent.setup()
  const { get, post, client } = renderDialog()
  client.setQueryData(['users', 'example'], [])
  client.setQueryData(['system-options'], [])
  let polls = 0
  get.mockImplementation(async (url) => {
    if (url === taskEndpoint) {
      polls++
      const next =
        polls === 1
          ? { ...task, status: 'running' }
          : {
              ...task,
              status: 'succeeded',
              result: {
                ...stats,
                disabled: 2100,
                revoked_sessions: 3210,
              },
            }
      return { data: { success: true, data: next } }
    }
    return { data: { success: true, data: preview } }
  })
  const dialog = await openPreview(user)
  const confirm = within(dialog).getByRole('button', {
    name: 'Confirm and block',
  })
  await waitFor(() => expect(confirm).toBeEnabled())
  await user.dblClick(confirm)

  expect(
    await within(dialog).findByText('IP detection completed')
  ).toBeVisible()
  expect(within(dialog).getByText('Accounts disabled')).toBeVisible()
  expect(within(dialog).getByText('2,100')).toBeVisible()
  expect(within(dialog).getByText('3,210')).toBeVisible()
  expect(post).toHaveBeenCalledExactlyOnceWith(endpoint, preview)
  expect(get).toHaveBeenCalledWith(taskEndpoint)
  await waitFor(() => {
    expect(client.getQueryState(['users', 'example'])?.isInvalidated).toBe(true)
    expect(client.getQueryState(['system-options'])?.isInvalidated).toBe(true)
  })
})

it.each([
  'Detection results changed. Preview again before continuing.',
  'An IP enforcement task is already running.',
])(
  'shows a conflict, then requires a fresh preview before another confirmation',
  async (messageKey) => {
    const user = userEvent.setup()
    const { get, post } = renderDialog()
    post.mockRejectedValueOnce({
      response: {
        status: 409,
        data: { success: false, message_key: messageKey },
      },
    })
    const dialog = await openPreview(user)
    const confirm = within(dialog).getByRole('button', {
      name: 'Confirm and block',
    })
    await waitFor(() => expect(confirm).toBeEnabled())
    await user.click(confirm)

    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      messageKey
    )
    expect(
      within(dialog).queryByRole('button', { name: 'Confirm and block' })
    ).not.toBeInTheDocument()
    get.mockResolvedValue({
      data: {
        success: true,
        data: {
          ...preview,
          preview_id: 'signed-preview-2',
          blocked_ip_count: 14,
        },
      },
    })
    await user.click(
      within(dialog).getByRole('button', { name: 'Preview again' })
    )
    expect(await within(dialog).findByText('14')).toBeVisible()
    expect(post).toHaveBeenCalledTimes(1)
  }
)

it('shows a failed task and offers a fresh preview without restarting the task', async () => {
  const user = userEvent.setup()
  const { get, post } = renderDialog()
  get.mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === taskEndpoint
          ? { ...task, status: 'failed', error: 'The enforcement task failed.' }
          : preview,
    },
  }))
  const dialog = await openPreview(user)
  const confirm = within(dialog).getByRole('button', {
    name: 'Confirm and block',
  })
  await waitFor(() => expect(confirm).toBeEnabled())
  await user.click(confirm)

  expect(await within(dialog).findByRole('alert')).toHaveTextContent(
    'The enforcement task failed.'
  )
  expect(
    within(dialog).getByRole('button', { name: 'Preview again' })
  ).toBeEnabled()
  expect(post).toHaveBeenCalledTimes(1)
})
