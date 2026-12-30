import { describe, expect, test } from 'bun:test'
import { aiConnectionFormSchema, passwordSchema, profileSchema } from '../../src/components/account/form-schemas.ts'

const profile = { firstName: 'Maria', lastName: 'Silva', email: 'maria@example.com', phone: '+5511999999999' }

describe('account form validation', () => {
  test('accepts a valid profile and rejects missing names and invalid contact information', () => {
    expect(profileSchema.safeParse(profile).success).toBe(true)
    expect(profileSchema.parse({ ...profile, firstName: ' Maria ', lastName: ' Silva ' })).toEqual(profile)
    for (const invalid of [
      { ...profile, firstName: '' },
      { ...profile, firstName: '   ' },
      { ...profile, lastName: '' },
      { ...profile, email: 'not-an-email' },
      { ...profile, phone: '' },
      { ...profile, phone: '+123' },
    ]) expect(profileSchema.safeParse(invalid).success).toBe(false)
  })

  test('requires the current password, at least eight characters and matching confirmation', () => {
    expect(passwordSchema.safeParse({ currentPassword: 'old', password: '12345678', confirmPassword: '12345678' }).success).toBe(true)
    const withSpaces = { currentPassword: ' old ', password: ' new pass ', confirmPassword: ' new pass ' }
    expect(passwordSchema.parse(withSpaces)).toEqual(withSpaces)
    for (const invalid of [
      { currentPassword: '', password: '12345678', confirmPassword: '12345678' },
      { currentPassword: 'old', password: '1234567', confirmPassword: '1234567' },
      { currentPassword: 'old', password: '12345678', confirmPassword: 'different' },
      { currentPassword: 'old', password: '12345678', confirmPassword: '' },
    ]) expect(passwordSchema.safeParse(invalid).success).toBe(false)
  })

  test('checks the address, the key and the model of an AI provider', () => {
    const connection = { provider: 'compatible' as const, baseUrl: ' https://ai.example.com:8443/v1 ', apiKey: ' sk-1 ', model: ' small ', transcriptionModel: ' voice ' }
    const schema = aiConnectionFormSchema(true)
    expect(schema.parse(connection)).toEqual({ provider: 'compatible', baseUrl: 'https://ai.example.com:8443/v1', apiKey: 'sk-1', model: 'small', transcriptionModel: 'voice' })
    // The address belongs only to the providers that need one, and an existing key can stay.
    expect(schema.safeParse({ ...connection, provider: 'openai', baseUrl: '' }).success).toBe(true)
    expect(aiConnectionFormSchema(false).safeParse({ ...connection, apiKey: '' }).success).toBe(true)
    const wrong = (values: object) => schema.safeParse({ ...connection, ...values }).error?.issues.map(({ path }) => path.join())
    for (const baseUrl of ['', 'ai.example.com', 'http://ai.example.com', 'https://user:pass@ai.example.com', 'https://münchen.example', 'https://ai.example.com/a b', 'https:ai.example.com', 'https:///v1', 'https://ai.example.com/v1?', 'https://ai.example.com/v1#a', `https://ai.example.com/${'a'.repeat(500)}`])
      expect(wrong({ baseUrl })).toEqual(['baseUrl'])
    for (const apiKey of ['', ' ', 'sk 1', 'sk-ã', 'sk-1\u200b1', 'a'.repeat(513)]) expect(wrong({ apiKey })).toEqual(['apiKey'])
    for (const model of ['', 'two words', 'modèle', 'small\u200b', 'a'.repeat(201)]) expect(wrong({ model })).toEqual(['model'])
    for (const transcriptionModel of ['two words', 'modèle', 'a'.repeat(201)]) expect(wrong({ transcriptionModel })).toEqual(['transcriptionModel'])
    // Not every provider has one.
    expect(schema.parse({ ...connection, transcriptionModel: ' ' }).transcriptionModel).toBe('')
    expect(wrong({ baseUrl: '', apiKey: '', model: '' })?.sort()).toEqual(['apiKey', 'baseUrl', 'model'])
  })
})
