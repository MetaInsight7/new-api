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
import { describe, expect, test } from 'vitest'

import type { Channel } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  buildSettingJSON,
  channelFormSchema,
  transformChannelToFormDefaults,
} from '../channel-form'

function channelWithSetting(setting: string): Channel {
  return {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    id: 7,
    name: 'OpenAI',
    type: 1,
    key: '',
    models: 'gpt-5',
    group: 'default',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance: 0,
    balance_updated_time: 0,
    setting,
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
  } as Channel
}

describe('channel cache token factor', () => {
  test('inherits the group when the setting is absent', () => {
    const defaults = transformChannelToFormDefaults(
      channelWithSetting('{"proxy":"https://proxy.example"}')
    )

    expect(defaults.cache_token_factor_mode).toBe('inherit')
    expect(defaults.cache_token_factor).toBeUndefined()
    expect(JSON.parse(buildSettingJSON(defaults))).not.toHaveProperty(
      'cache_token_factor'
    )
  })

  test('round-trips an explicit channel factor of one', () => {
    const defaults = transformChannelToFormDefaults(
      channelWithSetting('{"cache_token_factor":1}')
    )

    expect(defaults.cache_token_factor_mode).toBe('custom')
    expect(defaults.cache_token_factor).toBe(1)
    expect(JSON.parse(buildSettingJSON(defaults))).toMatchObject({
      cache_token_factor: 1,
    })
  })

  test('serializes zero and removes the field when switched to inherit', () => {
    const custom = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      cache_token_factor_mode: 'custom' as const,
      cache_token_factor: 0,
    }
    expect(JSON.parse(buildSettingJSON(custom))).toMatchObject({
      cache_token_factor: 0,
    })

    expect(
      JSON.parse(
        buildSettingJSON({ ...custom, cache_token_factor_mode: 'inherit' })
      )
    ).not.toHaveProperty('cache_token_factor')
  })

  test('requires a custom value in the supported range', () => {
    const validBase = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'OpenAI',
      models: 'gpt-5',
    }
    expect(
      channelFormSchema.safeParse({
        ...validBase,
        cache_token_factor_mode: 'custom',
        cache_token_factor: undefined,
      }).success
    ).toBe(false)
    expect(
      channelFormSchema.safeParse({
        ...validBase,
        cache_token_factor_mode: 'custom',
        cache_token_factor: 1.01,
      }).success
    ).toBe(false)
    expect(
      channelFormSchema.safeParse({
        ...validBase,
        cache_token_factor_mode: 'custom',
        cache_token_factor: 0.75,
      }).success
    ).toBe(true)
  })
})
