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
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getServerErrorSources } from '@/lib/server-error-message'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { AutomaticallyBlockedIPs } from './automatically-blocked-ips'
import {
  basicAuthSchema,
  ipAccessFieldErrors,
  splitIPBlacklist,
  type BasicAuthFormValues,
} from './basic-auth-form'
import { IPAccessSettings } from './ip-access-settings'

type BasicAuthSectionProps = {
  defaultValues: BasicAuthFormValues
  autoBlocks: string
}

export function BasicAuthSection(props: BasicAuthSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [pendingEnablement, setPendingEnablement] =
    useState<BasicAuthFormValues | null>(null)
  const [isSavingConfirmed, setIsSavingConfirmed] = useState(false)

  const formDefaults = useMemo<BasicAuthFormValues>(
    () => ({
      ...props.defaultValues,
      RegistrationIPBlacklist: splitIPBlacklist(
        props.defaultValues.RegistrationIPBlacklist
      ).join('\n'),
      EmailDomainWhitelist: props.defaultValues.EmailDomainWhitelist.split(',')
        .map((domain) => domain.trim())
        .filter(Boolean)
        .join('\n'),
    }),
    [props.defaultValues]
  )

  const form = useForm<BasicAuthFormValues>({
    resolver: zodResolver(basicAuthSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)

  const isSaving =
    form.formState.isSubmitting || updateOption.isPending || isSavingConfirmed

  const saveSettings = async (data: BasicAuthFormValues) => {
    const {
      DisableUsersOnIPBlockEnabled,
      LoginIPUserLimit,
      LoginIPWindowHours,
      RegistrationIPBlacklist,
      ...otherValues
    } = data
    const previousLimit = props.defaultValues.LoginIPUserLimit
    // Each option separately re-evaluates blocks. Stop or relax counting first
    // when loosening an active limit, and set the window before enabling it.
    const relaxesActiveLimit =
      previousLimit > 0 &&
      (LoginIPUserLimit === 0 || LoginIPUserLimit > previousLimit)
    const ipPolicyValues = relaxesActiveLimit
      ? { LoginIPUserLimit, LoginIPWindowHours }
      : { LoginIPWindowHours, LoginIPUserLimit }
    // Stop applying the policy before editing IP settings. Start applying it
    // after the operator's full IP policy has been saved successfully.
    const linkageOption = { DisableUsersOnIPBlockEnabled }
    const otherSettings = {
      ...otherValues,
      EmailDomainWhitelist: data.EmailDomainWhitelist.split('\n')
        .map((domain) => domain.trim())
        .filter(Boolean)
        .join(','),
      ...ipPolicyValues,
      RegistrationIPBlacklist: splitIPBlacklist(RegistrationIPBlacklist).join(
        ','
      ),
    }
    const nextValues: BasicAuthFormValues = DisableUsersOnIPBlockEnabled
      ? { ...otherSettings, ...linkageOption }
      : { ...linkageOption, ...otherSettings }
    const previousValues: BasicAuthFormValues = {
      ...props.defaultValues,
      RegistrationIPBlacklist: splitIPBlacklist(
        props.defaultValues.RegistrationIPBlacklist
      ).join(','),
    }

    for (const [key, value] of Object.entries(nextValues)) {
      const optionKey = key as keyof BasicAuthFormValues
      if (value === previousValues[optionKey]) continue

      try {
        await updateOption.mutateAsync({ key, value })
      } catch (error) {
        const errorMessage =
          ipAccessFieldErrors[key as keyof typeof ipAccessFieldErrors]
        if (
          errorMessage &&
          getServerErrorSources(error).some(
            (source) =>
              source.message_key === errorMessage ||
              source.message === errorMessage
          )
        ) {
          form.setError(optionKey, { type: 'server', message: errorMessage })
        }
        return
      }
    }
  }

  const submitSettings = form.handleSubmit(async (data) => {
    if (isSavingConfirmed || updateOption.isPending || pendingEnablement) return

    if (
      data.DisableUsersOnIPBlockEnabled &&
      !props.defaultValues.DisableUsersOnIPBlockEnabled
    ) {
      setPendingEnablement(data)
      return
    }

    await saveSettings(data)
  })

  const confirmEnablement = async () => {
    if (!pendingEnablement || isSavingConfirmed) return

    setPendingEnablement(null)
    setIsSavingConfirmed(true)
    try {
      await saveSettings(pendingEnablement)
    } finally {
      setIsSavingConfirmed(false)
    }
  }

  return (
    <SettingsSection title={t('Basic Authentication')}>
      <Form {...form}>
        <SettingsForm onSubmit={submitSettings}>
          <SettingsPageFormActions
            onSave={submitSettings}
            isSaving={isSaving}
          />
          <FormField
            control={form.control}
            name='PasswordLoginEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Password Login')}</FormLabel>
                  <FormDescription>
                    {t('Allow users to log in with password')}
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

          <FormField
            control={form.control}
            name='RegisterEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Registration Enabled')}</FormLabel>
                  <FormDescription>
                    {t('Allow new users to register')}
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

          <FormField
            control={form.control}
            name='PasswordRegisterEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Password Registration')}</FormLabel>
                  <FormDescription>
                    {t('Allow registration with password')}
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

          <FormField
            control={form.control}
            name='EmailVerificationEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Email Verification')}</FormLabel>
                  <FormDescription>
                    {t('Require email verification for new accounts')}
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

          <FormField
            control={form.control}
            name='EmailDomainRestrictionEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Email Domain Restriction')}</FormLabel>
                  <FormDescription>
                    {t('Only allow specific email domains')}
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

          <FormField
            control={form.control}
            name='EmailAliasRestrictionEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Email Alias Restriction')}</FormLabel>
                  <FormDescription>
                    {t('Block email aliases (e.g., user+alias@domain.com)')}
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

          <FormField
            control={form.control}
            name='EmailDomainWhitelist'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Email Domain Whitelist')}</FormLabel>
                <FormControl>
                  <Textarea
                    placeholder={t('example.com&#10;company.com')}
                    rows={4}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'One domain per line (only used when domain restriction is enabled)'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <IPAccessSettings />
        </SettingsForm>
      </Form>
      <ConfirmDialog
        open={pendingEnablement !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingEnablement(null)
            form.resetField('DisableUsersOnIPBlockEnabled')
          }
        }}
        title={t('Enable account disabling for blocked IPs?')}
        desc={
          <div className='space-y-2'>
            <p>
              {t(
                'Enabling this setting schedules a task to disable matching ordinary accounts. Disabled accounts lose access from every IP address.'
              )}
            </p>
            <p>
              {t(
                'The policy applies to ordinary accounts that have never successfully topped up since registration and have successfully signed in from a currently blocked IP address. This includes manual and automatic IP blocks, including new blocks.'
              )}
            </p>
            <p>
              {t(
                'Successful top-ups include online payments, redemption codes, and credit added by an administrator. Failed or incomplete top-ups do not count.'
              )}
            </p>
            <p>
              {t(
                'Administrators are exempt. Re-enabling accounts requires a separate action, even after unblocking the IP or turning off this setting.'
              )}
            </p>
          </div>
        }
        confirmText={t('Enable and disable matching accounts')}
        destructive
        handleConfirm={() => void confirmEnablement()}
      />
      <AutomaticallyBlockedIPs
        autoBlocks={props.autoBlocks}
        isSaving={isSaving}
        onUnblock={(ip) =>
          updateOption.mutateAsync({ key: 'LoginIPUnblock', value: ip })
        }
      />
    </SettingsSection>
  )
}
