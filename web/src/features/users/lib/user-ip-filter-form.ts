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
import { z } from 'zod'

import { ipAddressSchema } from '@/lib/ip-address'

const ipFilterAddress = z
  .string()
  .trim()
  .refine(
    (value) => !value || ipAddressSchema.safeParse(value).success,
    'Enter a valid IPv4 or IPv6 address.'
  )

export const userIPSearchAddress = ipFilterAddress
  .transform((value) => value || undefined)
  .optional()
  .catch(undefined)

export const userIPFilterForm = z.object({
  registrationIP: ipFilterAddress,
  loginIP: ipFilterAddress,
  lastLoginOnly: z.boolean(),
})

export type UserIPFilterValues = z.infer<typeof userIPFilterForm>
