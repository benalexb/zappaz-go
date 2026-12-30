import { describe, expect, test } from 'bun:test'
import {
  chatParticipants,
  decodeMentions,
  encodeMentions,
  filterMentions,
  jidLabel,
  keptMentions,
  mentionCandidates,
  mentionParts,
  mentionQuery,
  mentionText,
  separateMentions,
} from '../../src/lib/chat/mentions'
import type { MemberDTO } from '../../src/lib/chat/schemas'

const member = (jid: string, name: string | null, extra: Partial<MemberDTO> = {}): MemberDTO => ({
  jid, name, phoneNumber: null, lid: jid.endsWith('@lid') ? jid : null, isAdmin: false, isMe: false, ...extra,
})
const sent = (jid: string, name: string) => ({ fromMe: false, sender: { jid, name } })

test('a mention keeps a space to the letters next to it', () => {
  const jids = ['1001:7@lid', '55119@s.whatsapp.net']
  expect(separateMentions('@1001さん、@55119님', jids)).toBe('@1001 さん、@55119 님')
  expect(separateMentions('请@1001看', jids)).toBe('请 @1001 看')
  expect(separateMentions("@1001'ya @55119-nek (@1001)", jids)).toBe("@1001'ya @55119-nek (@1001)")
  // Other numbers and addresses are no mentions of the chosen members.
  expect(separateMentions('@10012 @1002x ana@1002x', jids)).toBe('@10012 @1002x ana@1002x')
  expect(separateMentions('@1001x', [])).toBe('@1001x')
})

describe('people of a group', () => {
  test('are found by LID, phone number and JID, with the best name known', () => {
    const people = chatParticipants(
      [
        member('1001@lid', 'José', { phoneNumber: '5511900000001' }),
        member('1002@lid', null),
        member('1003@lid', null, { phoneNumber: '5511900000003' }),
        member('1004@lid', null),
        member('1005@lid', 'Eu', { isMe: true }),
      ],
      [sent('1001:7@lid', 'Zé'), sent('1002@lid', 'Bia'), sent('1002@lid', 'Beatriz'), sent('1009@lid', 'Saiu do grupo')],
    )
    expect(people.get('1001')?.name).toBe('José')
    expect(people.get('5511900000001')?.name).toBe('José')
    expect(people.get('1002')?.name).toBe('Beatriz')
    expect(people.get('1003')?.name).toBe('+5511900000003')
    expect(people.get('1004')).toEqual({ name: null, isMe: false })
    expect(people.get('1005')?.isMe).toBe(true)
    expect(people.get('1009')?.name).toBe('Saiu do grupo')
    // The author of these messages is not known, so their names say nothing about who has that JID.
    expect(chatParticipants([], [sent('120363000000000001@g.us', 'Ana'), sent('120363000000000001@g.us', 'Beto')]).size).toBe(0)
    expect(jidLabel('5511900000001@s.whatsapp.net')).toBe('+5511900000001')
    expect(jidLabel('1004:2@lid')).toBe('1004')
  })

  test('get one label each to mention them, without the session itself', () => {
    const members = [
      member('1@lid', 'Ana  \n Paula'),
      member('2@lid', 'Maria', { phoneNumber: '5511900000002' }),
      member('3@lid', 'Maria'),
      member('4@lid', null),
      member('5@lid', 'Eu', { isMe: true }),
    ]
    const candidates = mentionCandidates(members, chatParticipants(members, []))
    expect(candidates.map(({ label }) => label)).toEqual(['Ana Paula', 'Maria (5511900000002)', 'Maria (3)', '4'])
    expect(filterMentions(candidates, 'MÁRIA').map(({ jid }) => jid)).toEqual(['2@lid', '3@lid'])
    expect(filterMentions(candidates, '90000').map(({ jid }) => jid)).toEqual(['2@lid'])
  })
})

test('an @ starts a mention only outside a word, and up to the caret', () => {
  expect(mentionQuery('@', 1)).toEqual({ start: 0, query: '' })
  expect(mentionQuery('oi @jos', 7)).toEqual({ start: 3, query: 'jos' })
  expect(mentionQuery('oi @jos e tal', 5)).toEqual({ start: 3, query: 'j' })
  expect(mentionQuery('(@ana p', 7)).toEqual({ start: 1, query: 'ana p' })
  expect(mentionQuery('@ana @b', 7)).toEqual({ start: 5, query: 'b' })
  for (const text of ['', 'oi', 'ana@example', '@ ', '@ana\n', `@${'a'.repeat(41)}`])
    expect(mentionQuery(text, text.length)).toBeNull()
})

describe('sent text', () => {
  const ana = { jid: '1@lid', label: 'Ana' }
  const anaPaula = { jid: '2@lid', label: 'Ana Paula' }
  test('has the numbers of the chosen members that are still in it', () => {
    expect(encodeMentions('oi @Ana Paula, @Ana e @Ana', [ana, anaPaula])).toEqual({ text: 'oi @2, @1 e @1', mentions: ['2@lid', '1@lid'] })
    expect(encodeMentions('@Ana Paulas', [ana, anaPaula])).toEqual({ text: '@1 Paulas', mentions: ['1@lid'] })
    expect(encodeMentions('@Anabela x@Ana @Bia', [ana])).toEqual({ text: '@Anabela x@Ana @Bia', mentions: [] })
    expect(encodeMentions('*@Ana*', [ana])).toEqual({ text: '*@1*', mentions: ['1@lid'] })
    expect(encodeMentions('@Ana', [])).toEqual({ text: '@Ana', mentions: [] })
  })
  test('accepts every character that a name can have', () => {
    const label = 'A.*+?^${}()|[]\\/-🎉'
    expect(encodeMentions(`@${label}!`, [{ jid: '55:3@s.whatsapp.net', label }])).toEqual({ text: '@55!', mentions: ['55:3@s.whatsapp.net'] })
  })
  test('becomes the text to edit, and the same text again', () => {
    const labels = new Map([['1', 'Ana'], ['2', 'Ana Paula']])
    const text = 'oi @1 e @2, @3 e @4'
    const decoded = decodeMentions(text, ['1@lid', '2@lid', '3@lid'], (user) => labels.get(user))
    expect(decoded).toEqual({ text: 'oi @Ana e @Ana Paula, @3 e @4', mentions: [ana, anaPaula] })
    expect(encodeMentions(decoded.text, decoded.mentions).text).toBe(text)
  })
})

describe('a number that WhatsApp has with a digit less', () => {
  const jids = ['553188887777@s.whatsapp.net', '5215511112222@s.whatsapp.net']
  const nameOf = (user: string) => ({ '553188887777': 'Ana', '541155556666': 'Bia' })[user]
  test('is the mention of its JID', () => {
    expect(mentionText('oi @5531988887777', jids, nameOf)).toBe('oi @Ana')
    expect(mentionText('oi @5491155556666', ['541155556666@s.whatsapp.net'], nameOf)).toBe('oi @Bia')
    // Only area codes from 31 lose the digit.
    expect(mentionText('oi @5511988887777', ['551188887777@s.whatsapp.net'], nameOf)).toBe('oi @5511988887777')
    expect(decodeMentions('oi @5531988887777', jids, nameOf)).toEqual({ text: 'oi @Ana', mentions: [{ jid: jids[0], label: 'Ana' }] })
  })
  test('stays mentioned after an edit of another word', () => {
    expect(keptMentions(jids, 'oi @5531988887777', 'olá @5531988887777')).toEqual(jids)
    expect(keptMentions(jids, 'oi @5531988887777', 'olá @553188887777')).toEqual(jids)
    // The second one has no number in the text, so the edit cannot take it out.
    expect(keptMentions(jids, 'oi @5531988887777', 'olá')).toEqual([jids[1]])
  })
})

test('a received text shows the names of its mentions', () => {
  const nameOf = (user: string) => ({ '1': 'Ana', '2': 'Bia' })[user]
  expect(mentionParts('oi @1, @3 e @2', ['1@lid', '3@lid'], nameOf)).toEqual([
    { offset: 0, text: 'oi ', mention: false },
    { offset: 3, text: '@Ana', mention: true },
    { offset: 5, text: ', ', mention: false },
    { offset: 7, text: '@3', mention: true },
    { offset: 9, text: ' e @2', mention: false },
  ])
  expect(mentionText('@1 @3', null, nameOf)).toBe('@Ana @3')
  expect(mentionText('@1', [], nameOf)).toBe('@1')
})
