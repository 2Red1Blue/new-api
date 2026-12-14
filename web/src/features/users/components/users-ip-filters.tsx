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
import { zodResolver } from '@hookform/resolvers/zod'
import { useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogClose } from '@/components/ui/dialog'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  userIPFilterForm,
  type UserIPFilterValues,
} from '../lib/user-ip-filter-form'
import type { UserIPSearch } from '../types'

type UsersIPFiltersProps = {
  filters: UserIPSearch
  onApply: (filters: UserIPSearch) => void
}

export function UsersIPFilters(props: UsersIPFiltersProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formId = useId()
  const [open, setOpen] = useState(false)
  const defaults = {
    registrationIP: props.filters.registration_ip ?? '',
    loginIP: props.filters.last_login_ip ?? props.filters.login_ip ?? '',
    lastLoginOnly: Boolean(props.filters.last_login_ip),
  }
  const form = useForm<UserIPFilterValues>({
    resolver: zodResolver(userIPFilterForm),
    defaultValues: defaults,
  })
  const activeCount =
    Number(Boolean(defaults.registrationIP)) + Number(Boolean(defaults.loginIP))

  const apply = (values: UserIPFilterValues) => {
    const loginIP = values.loginIP || undefined
    props.onApply({
      registration_ip: values.registrationIP || undefined,
      login_ip: values.lastLoginOnly ? undefined : loginIP,
      last_login_ip: values.lastLoginOnly ? loginIP : undefined,
    })
    setOpen(false)
  }

  const clear = () => {
    props.onApply({})
    setOpen(false)
  }

  return (
    <Dialog
      title={t('IP filters')}
      description={t('Enter one IPv4 or IPv6 address per field.')}
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) form.reset(defaults)
        setOpen(nextOpen)
      }}
      trigger={
        <Button
          type='button'
          size='sm'
          variant={activeCount ? 'secondary' : 'outline'}
        >
          {t('IP filters')}
          {activeCount > 0 && ' '}
          {activeCount > 0 && (
            <span>({formatNumber(activeCount, locale)})</span>
          )}
        </Button>
      }
      showCloseButton={false}
      footer={
        <>
          <DialogClose render={<Button type='button' variant='outline' />}>
            {t('Cancel')}
          </DialogClose>
          {activeCount > 0 && (
            <Button type='button' variant='outline' onClick={clear}>
              {t('Clear IP filters')}
            </Button>
          )}
          <Button type='submit' form={formId}>
            {t('Apply Filters')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formId}
          onSubmit={form.handleSubmit(apply)}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='registrationIP'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Registration IP')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder='192.0.2.10'
                    autoCapitalize='none'
                    autoComplete='off'
                    spellCheck={false}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='loginIP'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Login IP')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder='2001:db8::10'
                    autoCapitalize='none'
                    autoComplete='off'
                    spellCheck={false}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t('Matches any recorded successful sign-in by default.')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='lastLoginOnly'
            render={({ field }) => (
              <FormItem className='flex items-center gap-2'>
                <FormControl>
                  <Checkbox
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
                <FormLabel>{t('Only the most recent login')}</FormLabel>
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
