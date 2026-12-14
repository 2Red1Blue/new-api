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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { getSystemTask } from '@/features/system-settings/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { previewLinkedIPDisable, startLinkedIPDisable } from '../api'
import type { LinkedIPDisableTask } from '../types'

function linkedIPDisableTaskKey(taskId: string | null) {
  return ['linked-ip-disable', 'task', taskId] as const
}

function isFinished(task?: LinkedIPDisableTask) {
  return task?.status === 'succeeded' || task?.status === 'failed'
}

export function useLinkedIPDisable() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const dialogInstance = useId()
  const [open, setOpen] = useState(false)
  const [previewVersion, setPreviewVersion] = useState(0)
  const [taskId, setTaskId] = useState<string | null>(null)
  const submitted = useRef(false)
  const refreshedTask = useRef<string | null>(null)

  const preview = useQuery({
    enabled: open && taskId === null,
    queryKey: ['linked-ip-disable', 'preview', dialogInstance, previewVersion],
    queryFn: async ({ signal }) => {
      const snapshot = requireServerSuccess(
        await previewLinkedIPDisable(signal)
      ).data
      if (
        !snapshot ||
        (snapshot.linked_enabled &&
          snapshot.user_limit > 0 &&
          !snapshot.preview_id)
      ) {
        throw new Error(t('Could not load the detection preview.'))
      }
      return snapshot
    },
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
    refetchOnReconnect: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })

  const task = useQuery({
    queryKey: linkedIPDisableTaskKey(taskId),
    enabled: taskId !== null,
    queryFn: async () => {
      if (!taskId) throw new Error(t('Could not load the detection task.'))

      const current = requireServerSuccess(
        await getSystemTask<LinkedIPDisableTask>(taskId)
      ).data
      if (!current || current.task_id !== taskId) {
        throw new Error(t('Could not load the detection task.'))
      }
      return current
    },
    retry: 2,
    refetchOnWindowFocus: false,
    refetchInterval: (query) => {
      if (query.state.status === 'error' || isFinished(query.state.data)) {
        return false
      }
      return 1000
    },
    meta: { errorToast: false },
  })

  const start = useMutation({
    mutationFn: async (snapshot: NonNullable<typeof preview.data>) => {
      // Submit the entire server snapshot, including its preview_id.
      const accepted = requireServerSuccess(
        await startLinkedIPDisable(snapshot)
      ).data
      if (!accepted?.task_id) {
        throw new Error(t('Could not start the detection task.'))
      }
      return accepted
    },
    retry: false,
    onSuccess: (accepted) => {
      queryClient.setQueryData(
        linkedIPDisableTaskKey(accepted.task_id),
        accepted
      )
      setTaskId(accepted.task_id)
    },
    onSettled: () => {
      submitted.current = false
    },
    meta: { errorToast: false },
  })

  useEffect(() => {
    if (
      !task.data ||
      !isFinished(task.data) ||
      refreshedTask.current === task.data.task_id
    ) {
      return
    }

    refreshedTask.current = task.data.task_id
    void queryClient.invalidateQueries({ queryKey: ['users'] })
    void queryClient.invalidateQueries({ queryKey: ['system-options'] })
  }, [queryClient, task.data])

  const previewAgain = () => {
    setTaskId(null)
    start.reset()
    setPreviewVersion((previous) => previous + 1)
  }

  const openDetection = () => {
    if (taskId === null || isFinished(task.data)) previewAgain()
    setOpen(true)
  }

  const changeOpen = (nextOpen: boolean) => {
    if (nextOpen || !submitted.current) setOpen(nextOpen)
  }

  const canConfirm =
    preview.data?.linked_enabled === true &&
    preview.data.user_limit > 0 &&
    Boolean(preview.data.preview_id) &&
    !preview.isFetching &&
    !start.isError &&
    !start.isPending &&
    taskId === null

  const confirm = () => {
    if (submitted.current || !canConfirm || !preview.data) return

    submitted.current = true
    start.mutate(preview.data)
  }

  return {
    open,
    openDetection,
    changeOpen,
    previewAgain,
    preview,
    start,
    task,
    taskId,
    canConfirm,
    confirm,
  }
}
