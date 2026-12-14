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
import { afterEach, beforeEach, describe, expect, test } from 'vitest'

import { useAuthStore } from './auth-store'

const user = { id: 42, username: 'qianshan', role: 100 }

describe('auth store', () => {
  beforeEach(() => {
    localStorage.removeItem('user')
    localStorage.removeItem('uid')
  })

  afterEach(() => {
    useAuthStore.getState().auth.reset('idle')
  })

  test('setting the user keeps the account data in memory', () => {
    useAuthStore.getState().auth.setUser(user)

    expect(useAuthStore.getState().auth.user).toEqual(user)
    expect(localStorage.getItem('user')).toBeNull()
    expect(localStorage.getItem('uid')).toBeNull()
  })

  test('reset clears the current user', () => {
    useAuthStore.getState().auth.setUser(user)

    useAuthStore.getState().auth.reset()

    expect(useAuthStore.getState().auth.user).toBeNull()
  })
})
