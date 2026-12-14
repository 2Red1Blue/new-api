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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, it, onTestFinished, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { BasicAuthSection } from '../basic-auth-section'

const invalidMessage =
  'Invalid registration IP blacklist. Enter IPv4 or IPv6 addresses separated by commas or whitespace.'

function SettingsFixture(props: { blacklist: string }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)

  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <BasicAuthSection
          defaultValues={{
            PasswordLoginEnabled: true,
            PasswordRegisterEnabled: true,
            EmailVerificationEnabled: false,
            RegisterEnabled: true,
            EmailDomainRestrictionEnabled: false,
            EmailAliasRestrictionEnabled: false,
            EmailDomainWhitelist: '',
            RegistrationIPBlacklist: props.blacklist,
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

function renderSettings(blacklist = '') {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const client = new QueryClient()
  onTestFinished(() => client.clear())
  render(
    <QueryClientProvider client={client}>
      <SettingsFixture blacklist={blacklist} />
    </QueryClientProvider>
  )
  return {
    put,
    field: screen.getByRole('textbox', { name: 'Registration IP blacklist' }),
    save: screen.getByRole('button', { name: 'Save Changes' }),
  }
}

it('saves IPv4 and IPv6 addresses entered with commas, spaces and line breaks', async () => {
  const user = userEvent.setup()
  const { put, field, save } = renderSettings()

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
  const { put, field, save } = renderSettings('192.0.2.1,2001:db8::1')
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
    const { put, field, save } = renderSettings()
    await user.type(field, `192.0.2.1, ${invalidAddress.replaceAll('[', '[[')}`)
    await user.click(save)

    expect(await screen.findByText(invalidMessage)).toBeVisible()
    expect(field).toBeInvalid()
    expect(put).not.toHaveBeenCalled()
  }
)

it('shows a server validation failure beside the entered address list', async () => {
  const user = userEvent.setup()
  const { put, field, save } = renderSettings()
  put.mockResolvedValue({
    data: { success: false, message_key: invalidMessage },
  })

  await user.type(field, '192.0.2.1')
  await user.click(save)

  await waitFor(() => expect(field).toBeInvalid())
  expect(field).toHaveValue('192.0.2.1')
})
