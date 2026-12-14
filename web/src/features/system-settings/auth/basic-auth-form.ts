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
import * as z from 'zod'

export const ipAccessFieldErrors = {
  RegistrationIPBlacklist:
    'Invalid IP blacklist. Enter IPv4 or IPv6 addresses separated by commas or whitespace.',
  LoginIPUserLimit:
    'The login IP user limit must be an integer from 0 to 1000000.',
  LoginIPWindowHours:
    'The login IP window must be an integer from 1 to 720 hours.',
} as const

export const ipAddressSchema = z.union([z.ipv4(), z.ipv6()])

export function splitIPBlacklist(value: string): string[] {
  return value.split(/[,\p{White_Space}]+/u).filter(Boolean)
}

export const basicAuthSchema = z.object({
  PasswordLoginEnabled: z.boolean(),
  PasswordRegisterEnabled: z.boolean(),
  EmailVerificationEnabled: z.boolean(),
  RegisterEnabled: z.boolean(),
  EmailDomainRestrictionEnabled: z.boolean(),
  EmailAliasRestrictionEnabled: z.boolean(),
  EmailDomainWhitelist: z.string(),
  DisableUsersOnIPBlockEnabled: z.boolean(),
  LoginIPWindowHours: z
    .number({ error: ipAccessFieldErrors.LoginIPWindowHours })
    .int(ipAccessFieldErrors.LoginIPWindowHours)
    .min(1, ipAccessFieldErrors.LoginIPWindowHours)
    .max(720, ipAccessFieldErrors.LoginIPWindowHours),
  LoginIPUserLimit: z
    .number({ error: ipAccessFieldErrors.LoginIPUserLimit })
    .int(ipAccessFieldErrors.LoginIPUserLimit)
    .min(0, ipAccessFieldErrors.LoginIPUserLimit)
    .max(1_000_000, ipAccessFieldErrors.LoginIPUserLimit),
  RegistrationIPBlacklist: z
    .string()
    .refine(
      (value) =>
        splitIPBlacklist(value).every(
          (address) => ipAddressSchema.safeParse(address).success
        ),
      ipAccessFieldErrors.RegistrationIPBlacklist
    ),
})

export type BasicAuthFormValues = z.infer<typeof basicAuthSchema>
