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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { DialogClose } from '@/components/ui/dialog'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import {
  getServerErrorMessage,
  translateServerText,
} from '@/lib/server-error-message'

import { useLinkedIPDisable } from '../hooks/use-linked-ip-disable'
import type { LinkedIPDisableStats } from '../types'

function DetectionStats(props: {
  stats: LinkedIPDisableStats
  result: boolean
  revokedSessions?: number
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const metrics = [
    { label: t('Login IP window (hours)'), value: props.stats.window_hours },
    { label: t('Login IP account limit'), value: props.stats.user_limit },
    { label: t('New IP blocks'), value: props.stats.new_ip_count },
    {
      label: t('Total unique IPs on the blacklist after detection'),
      value: props.stats.blocked_ip_count,
    },
    { label: t('Enabled accounts in this scan'), value: props.stats.matched },
    { label: t('Accounts protected by top-ups'), value: props.stats.recharged },
    {
      label: props.result
        ? t('Accounts disabled')
        : t('Accounts expected to be disabled'),
      value: props.stats.disabled,
    },
  ]

  if (props.revokedSessions !== undefined) {
    metrics.push({ label: t('Revoked sessions'), value: props.revokedSessions })
  }

  return (
    <dl className='grid gap-2 sm:grid-cols-2'>
      {metrics.map((metric) => (
        <div
          key={metric.label}
          className='bg-muted/40 flex items-baseline justify-between gap-3 rounded-md px-3 py-2'
        >
          <dt className='text-muted-foreground'>{metric.label}</dt>
          <dd className='shrink-0 font-medium tabular-nums'>
            {formatNumber(metric.value, locale)}
          </dd>
        </div>
      ))}
    </dl>
  )
}

export function LinkedIPDisableDialog() {
  const { t } = useTranslation()
  const operation = useLinkedIPDisable()
  const { preview, start, task } = operation
  const title = t('Detect and block')
  const hasTask = operation.taskId !== null
  const taskFailed = task.data?.status === 'failed'
  const taskCompleted = task.data?.status === 'succeeded'
  const result = taskCompleted ? task.data?.result : undefined
  const canRetryStatus = task.isError || (taskCompleted && !result)
  const canPreviewAgain = taskFailed || start.isError || preview.isError
  const previewDisabled =
    preview.data &&
    (!preview.data.linked_enabled || preview.data.user_limit === 0)

  let errorMessage: string | undefined
  if (task.isError) {
    errorMessage = getServerErrorMessage(
      task.error,
      t('Could not load the detection task.')
    )
  } else if (taskFailed) {
    errorMessage = task.data?.error
      ? translateServerText(t, task.data.error)
      : t('Task failed')
  } else if (taskCompleted && !result) {
    errorMessage = t('The detection task completed without a result.')
  } else if (start.isError) {
    errorMessage = getServerErrorMessage(
      start.error,
      t('Could not start the detection task.')
    )
  } else if (preview.isError) {
    errorMessage = getServerErrorMessage(
      preview.error,
      t('Could not load the detection preview.')
    )
  }

  return (
    <>
      <Button
        type='button'
        size='sm'
        variant='outline'
        onClick={operation.openDetection}
      >
        {title}
      </Button>
      <Dialog
        title={title}
        description={t(
          'This scans successful sign-ins across the entire site. Each IP is evaluated independently and permanently blocked if its distinct account count exceeds the configured limit.'
        )}
        open={operation.open}
        onOpenChange={operation.changeOpen}
        showCloseButton={false}
        footer={
          <>
            <DialogClose
              render={
                <Button
                  type='button'
                  variant='outline'
                  disabled={start.isPending}
                />
              }
            >
              {t(hasTask ? 'Close' : 'Cancel')}
            </DialogClose>
            {canRetryStatus && (
              <Button
                type='button'
                disabled={task.isFetching}
                onClick={() => void task.refetch()}
              >
                {t('Retry')}
              </Button>
            )}
            {canPreviewAgain && (
              <Button type='button' onClick={operation.previewAgain}>
                {t('Preview again')}
              </Button>
            )}
            {!hasTask && !canPreviewAgain && (
              <Button
                type='button'
                variant='destructive'
                disabled={!operation.canConfirm}
                onClick={operation.confirm}
              >
                {t('Confirm and block')}
              </Button>
            )}
          </>
        }
      >
        <div className='space-y-3'>
          {errorMessage && (
            <Alert variant='destructive' role='alert'>
              <AlertDescription>{errorMessage}</AlertDescription>
            </Alert>
          )}
          {result && (
            <>
              <p className='text-sm font-medium' role='status'>
                {t('IP detection completed')}
              </p>
              <DetectionStats
                stats={result}
                result
                revokedSessions={result.revoked_sessions}
              />
            </>
          )}
          {!errorMessage &&
            (start.isPending || (hasTask && !taskCompleted)) && (
              <div role='status'>
                <LoadingState
                  inline
                  message={t('IP detection is running...')}
                />
              </div>
            )}
          {!hasTask &&
            !start.isPending &&
            !preview.isError &&
            (preview.data ? (
              <>
                <p className='text-muted-foreground text-sm'>
                  {t(
                    'Only ordinary accounts linked to a blocked IP with no successful top-up since registration are disabled. Successful top-ups protect the account, while blocked IP addresses still reject requests.'
                  )}
                </p>
                <DetectionStats stats={preview.data} result={false} />
                {previewDisabled && (
                  <Alert>
                    <AlertDescription>
                      {t(
                        'Enable IP blocking and linked account disabling before running detection.'
                      )}{' '}
                      <Link
                        to='/system-settings/auth/$section'
                        params={{ section: 'basic-auth' }}
                        className='font-medium underline underline-offset-4'
                      >
                        {t('Basic Authentication')}
                      </Link>
                    </AlertDescription>
                  </Alert>
                )}
              </>
            ) : (
              <div role='status'>
                <LoadingState
                  inline
                  message={t('Preparing detection preview...')}
                />
              </div>
            ))}
        </div>
      </Dialog>
    </>
  )
}
