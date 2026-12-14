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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import { SettingsCard } from '../components/settings-card'
import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { safeNumberFieldProps } from '../utils/numeric-field'
import type { BasicAuthFormValues } from './basic-auth-form'

export function IPAccessSettings() {
  const { t } = useTranslation()
  const { control } = useFormContext<BasicAuthFormValues>()

  return (
    <SettingsCard title={t('IP access control')} className='shadow-none'>
      <div className='space-y-5'>
        <FormField
          control={control}
          name='RegistrationIPBlacklist'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Manual IP blacklist')}</FormLabel>
              <FormControl>
                <Textarea
                  placeholder={'192.0.2.10\n2001:db8::10'}
                  rows={4}
                  autoCapitalize='none'
                  spellCheck={false}
                  {...field}
                />
              </FormControl>
              <FormDescription>
                {t(
                  'Enter individual IPv4 or IPv6 addresses separated by commas or whitespace. Leave blank to clear the list.'
                )}{' '}
                {t(
                  'Blocks all requests from listed addresses, including API requests and requests from signed-in users.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />

        <div className='grid gap-4 sm:grid-cols-2'>
          <FormField
            control={control}
            name='LoginIPUserLimit'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Login IP account limit')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    max={1_000_000}
                    step={1}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Set to 0 to stop new automatic blocks. Existing blocks stay in effect until manually lifted.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={control}
            name='LoginIPWindowHours'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Login IP window (hours)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={720}
                    step={1}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>

        <p className='text-muted-foreground text-sm'>
          {t(
            'An IP address is blocked when the number of distinct accounts that successfully sign in from it exceeds the limit within the rolling window. Failed sign-ins and session refreshes do not count.'
          )}
        </p>

        <FormField
          control={control}
          name='DisableUsersOnIPBlockEnabled'
          render={({ field }) => (
            <SettingsSwitchItem>
              <SettingsSwitchContent>
                <FormLabel>
                  {t('Disable accounts linked to blocked IPs')}
                </FormLabel>
                <FormDescription className='space-y-1'>
                  <span className='block'>
                    {t(
                      'The policy applies to ordinary accounts that have never successfully topped up since registration and have successfully signed in from a currently blocked IP address. This includes manual and automatic IP blocks, including new blocks.'
                    )}
                  </span>
                  <span className='block'>
                    {t(
                      'Successful top-ups include online payments, redemption codes, and credit added by an administrator. Failed or incomplete top-ups do not count.'
                    )}
                  </span>
                  <span className='block'>
                    {t(
                      'Administrators are exempt. Re-enabling accounts requires a separate action, even after unblocking the IP or turning off this setting.'
                    )}
                  </span>
                </FormDescription>
              </SettingsSwitchContent>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </SettingsSwitchItem>
          )}
        />
      </div>
    </SettingsCard>
  )
}
