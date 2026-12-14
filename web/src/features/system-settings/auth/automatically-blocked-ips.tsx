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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestamp } from '@/lib/format'

import { SettingsCard } from '../components/settings-card'
import { ipAddressSchema } from './basic-auth-form'

const autoBlocksSchema = z.array(
  z.object({
    ip: ipAddressSchema,
    users: z.number().int().nonnegative(),
    blocked_at: z.number().int().nonnegative(),
  })
)

type AutomaticallyBlockedIPsProps = {
  autoBlocks: string
  isSaving: boolean
  onUnblock: (ip: string) => Promise<unknown>
}

export function AutomaticallyBlockedIPs(props: AutomaticallyBlockedIPsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [search, setSearch] = useState('')
  const [selectedIP, setSelectedIP] = useState<string | null>(null)

  const blocks = useMemo(() => {
    try {
      const result = autoBlocksSchema.safeParse(JSON.parse(props.autoBlocks))
      return result.success ? result.data : null
    } catch {
      return null
    }
  }, [props.autoBlocks])

  const unblockSelectedIP = async () => {
    if (!selectedIP || props.isSaving) return

    try {
      await props.onUnblock(selectedIP)
      setSelectedIP(null)
    } catch {
      // The shared option mutation displays the error.
    }
  }

  const autoBlocksLabel = t('Automatically blocked IPs')
  const addressQuery = search.trim().toLowerCase()
  const visibleBlocks =
    blocks?.filter((block) => block.ip.toLowerCase().includes(addressQuery)) ??
    []

  return (
    <SettingsCard title={autoBlocksLabel} className='shadow-none'>
      <div className='space-y-3'>
        {blocks !== null && blocks.length > 0 && (
          <Input
            type='search'
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            aria-label={t('Search blocked IP addresses')}
            placeholder={t('Search blocked IP addresses')}
            className='sm:max-w-xs'
          />
        )}
        {blocks === null ? (
          <p role='status' className='text-muted-foreground text-sm'>
            {t('Could not read automatic IP blocks.')}
          </p>
        ) : (
          <StaticDataTable
            data={visibleBlocks}
            getRowKey={(block) => block.ip}
            className='max-h-72 overflow-auto'
            containerProps={{
              role: 'region',
              'aria-label': autoBlocksLabel,
              tabIndex: 0,
            }}
            tableProps={{ withContainer: false }}
            emptyContent={
              blocks.length
                ? t('No matching IP addresses.')
                : t('No automatically blocked IPs.')
            }
            columns={[
              {
                id: 'ip',
                header: t('IP address'),
                cellClassName:
                  'max-w-64 font-mono wrap-anywhere whitespace-normal',
                cell: (block) => block.ip,
              },
              {
                id: 'users',
                header: t('Accounts when blocked'),
                cell: (block) => formatNumber(block.users, locale),
              },
              {
                id: 'blocked_at',
                header: t('Blocked at'),
                cell: (block) => formatTimestamp(block.blocked_at),
              },
              {
                id: 'actions',
                header: t('Actions'),
                className: 'text-right',
                cellClassName: 'text-right',
                cell: (block) => (
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    aria-label={t('Unblock {{ip}}', { ip: block.ip })}
                    disabled={props.isSaving}
                    onClick={() => setSelectedIP(block.ip)}
                  >
                    {t('Unblock')}
                  </Button>
                ),
              },
            ]}
          />
        )}
      </div>

      <ConfirmDialog
        open={selectedIP !== null}
        onOpenChange={(open) => {
          if (!open && !props.isSaving) setSelectedIP(null)
        }}
        title={t('Unblock {{ip}}?', { ip: selectedIP })}
        desc={t(
          'Unblocking clears this IP address’s account count. Remove the address from the manual blacklist as well if it is listed there.'
        )}
        confirmText={t('Unblock')}
        handleConfirm={() => void unblockSelectedIP()}
        isLoading={props.isSaving}
      />
    </SettingsCard>
  )
}
