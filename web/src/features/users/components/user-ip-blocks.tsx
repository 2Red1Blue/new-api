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
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { DialogClose } from '@/components/ui/dialog'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

import { isUserDeleted, USER_STATUS, USER_STATUSES } from '../constants'
import type { User } from '../types'

export function UserIPCell(props: { ip?: string; blocked?: boolean }) {
  const { t } = useTranslation()

  return (
    <div className='flex max-w-[210px] flex-wrap items-center gap-x-2 gap-y-1'>
      <bdi className='min-w-0 font-mono wrap-anywhere'>
        {props.ip || t('Unknown')}
      </bdi>
      {props.ip && props.blocked && (
        <StatusBadge
          label={t('IP blocked')}
          variant='danger'
          copyable={false}
          className='h-auto min-h-5 max-w-full whitespace-normal'
        />
      )}
    </div>
  )
}

type BlockedLoginIPsDialogProps = {
  user: User
  entries: NonNullable<User['blocked_login_ips']>
}

export function BlockedLoginIPsDialog(props: BlockedLoginIPsDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const title = t('Blocked login IPs')
  const status = isUserDeleted(props.user)
    ? USER_STATUS.DELETED
    : props.user.status
  const statusConfig = USER_STATUSES[status as keyof typeof USER_STATUSES]

  return (
    <Dialog
      title={title}
      description={t(
        'IP blocks restrict requests from these addresses. An enabled account can still use other IP addresses. A disabled account cannot access the service from any IP address.'
      )}
      trigger={
        <Button
          type='button'
          variant='outline'
          size='xs'
          className='h-auto min-h-6 max-w-full self-start whitespace-normal'
        >
          {title}{' '}
          <span className='tabular-nums'>
            ({formatNumber(props.entries.length, locale)})
          </span>
        </Button>
      }
      showCloseButton={false}
      footer={
        <DialogClose render={<Button type='button' variant='outline' />}>
          {t('Close')}
        </DialogClose>
      }
    >
      <dl className='mb-3 flex items-center gap-2 text-sm'>
        <dt className='text-muted-foreground'>{t('Status')}</dt>
        <dd>
          <StatusBadge
            label={t(statusConfig?.labelKey ?? 'Unknown')}
            variant={statusConfig?.variant}
            copyable={false}
          />
        </dd>
      </dl>
      <div className='text-muted-foreground mb-3 space-y-1 text-sm'>
        <p>
          {t(
            'When enabled, account disabling on IP blocks applies to ordinary accounts with no successful top-up since registration and a successful sign-in from a currently blocked IP address.'
          )}
        </p>
        <p>
          {t(
            'Successful top-ups include online payments, redemption codes, and credit added by an administrator. Failed or incomplete top-ups do not count.'
          )}
        </p>
      </div>
      <StaticDataTable
        data={props.entries}
        getRowKey={(entry) => entry.ip}
        className='max-h-72 overflow-auto'
        containerProps={{ role: 'region', 'aria-label': title, tabIndex: 0 }}
        tableProps={{ withContainer: false }}
        columns={[
          {
            id: 'ip',
            header: t('IP address'),
            cellClassName: 'font-mono wrap-anywhere whitespace-normal',
            cell: (entry) => <bdi>{entry.ip}</bdi>,
          },
          {
            id: 'last_login_at',
            header: t('Last Login'),
            cellClassName: 'whitespace-normal',
            cell: (entry) => formatTimestampToDate(entry.last_login_at),
          },
        ]}
      />
    </Dialog>
  )
}
