import type { MemberDTO, MessageDTO } from './schemas'
import { searchText } from './search-text'

/** A member chosen in a text. The text shows `@label`, and WhatsApp gets `@number` and the JID. */
export interface Mention {
  jid: string
  label: string
}
export interface MentionCandidate extends Mention {
  name: string
  phoneNumber: string | null
}
/** People of the open conversation by each number that a JID or a text can have for them. */
export type Participants = ReadonlyMap<string, { name: string | null; isMe: boolean }>

export function jidUser(jid: string): string {
  return jid.split('@')[0].split(':')[0]
}
/** The number in the JID that a send makes of a number: some of Brazil, Mexico and Argentina lose a digit. */
function sentUser(number: string): string {
  const digits = number.replace(/^(52|54)\d(\d{10})$/, '$1$2')
  const [, area, local] = /^55(\d{2})\d([7-9]\d{7})$/.exec(digits) ?? []
  return area && Number(area) >= 31 ? `55${area}${local}` : digits
}
/** The mention that an `@number` of a text stands for. */
const mentionOf = (number: string, jids: readonly string[]) =>
  jids.find((jid) => jidUser(jid) === number) ??
  jids.find((jid) => jidUser(jid) === sentUser(number))
/** What to show for a person without a name. Only a phone number starts with +. */
export function jidLabel(jid: string): string {
  return jid.endsWith('@s.whatsapp.net') ? `+${jidUser(jid)}` : jidUser(jid)
}
/** Without its author, a group message has the group itself as the sender. */
export const isPerson = (jid: string | null): jid is string => !!jid && !jid.endsWith('@g.us')
const memberUsers = (member: MemberDTO) =>
  [jidUser(member.jid), member.lid && jidUser(member.lid), member.phoneNumber].filter(
    (user) => !!user,
  ) as string[]

export function chatParticipants(
  members: readonly MemberDTO[],
  messages: readonly Pick<MessageDTO, 'fromMe' | 'sender'>[],
): Participants {
  const people = new Map<string, { name: string | null; isMe: boolean }>()
  for (const { fromMe, sender } of messages)
    if (!fromMe && isPerson(sender.jid) && sender.name)
      people.set(jidUser(sender.jid), { name: sender.name, isMe: false })
  for (const member of members) {
    const users = memberUsers(member)
    // The contacts can lack the name that a member's own messages have.
    const name =
      member.name ??
      users.map((user) => people.get(user)?.name).find((known) => !!known) ??
      (member.phoneNumber ? `+${member.phoneNumber}` : null)
    for (const user of users) people.set(user, { name, isMe: member.isMe })
  }
  return people
}

/** Members to mention. Each has a different label, so that `@label` in a text names one member. */
export function mentionCandidates(
  members: readonly MemberDTO[],
  people: Participants,
): MentionCandidate[] {
  const candidates = members
    .filter((member) => !member.isMe)
    .map(({ jid, phoneNumber }) => {
      const name =
        (people.get(jidUser(jid))?.name ?? '').replace(/\s+/g, ' ').trim() || jidUser(jid)
      return { jid, phoneNumber, name, label: name }
    })
  const uses = new Map<string, number>()
  for (const { name } of candidates) uses.set(name, (uses.get(name) ?? 0) + 1)
  return candidates.map((candidate) =>
    (uses.get(candidate.name) ?? 0) > 1
      ? {
          ...candidate,
          label: `${candidate.name} (${candidate.phoneNumber ?? jidUser(candidate.jid)})`,
        }
      : candidate,
  )
}

/** The `@name` that ends at the caret. An email address does not start one. */
export function mentionQuery(text: string, caret: number): { start: number; query: string } | null {
  const query = /(?:^|[^\p{L}\p{N}])@([^@\n]{0,40})$/u.exec(text.slice(0, caret))?.[1]
  if (query === undefined || /^\s/.test(query)) return null
  return { start: caret - query.length - 1, query }
}

export function filterMentions(candidates: readonly MentionCandidate[], query: string) {
  const search = searchText(query.trim())
  return candidates.filter(({ label, phoneNumber }) =>
    searchText(`${label} ${phoneNumber ?? ''}`).includes(search),
  )
}

/** The text and the JIDs that WhatsApp needs for the chosen members that the text still has. */
export function encodeMentions(text: string, chosen: readonly Mention[]) {
  const jids = new Map(chosen.map(({ label, jid }) => [label, jid]))
  if (!jids.size) return { text, mentions: [] }
  // The longest label first: `@Ana Paula` is not `@Ana`.
  const labels = [...jids.keys()]
    .sort((a, b) => b.length - a.length)
    .map((label) => label.replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&'))
  const mentions = new Set<string>()
  const encoded = text.replace(
    new RegExp(`(?<![\\p{L}\\p{N}])@(${labels.join('|')})(?![\\p{L}\\p{N}])`, 'gu'),
    (match, label: string) => {
      const jid = jids.get(label)
      if (!jid) return match
      mentions.add(jid)
      return `@${jidUser(jid)}`
    },
  )
  return { text: encoded, mentions: [...mentions] }
}

/** Turns a sent text back into one to edit. Members without a label keep their `@number`. */
export function decodeMentions(
  text: string,
  jids: readonly string[],
  labelOf: (user: string) => string | undefined,
) {
  const chosen: Mention[] = []
  const decoded = text.replace(/@(\d+)/g, (match, user: string) => {
    const jid = mentionOf(user, jids)
    const label = jid && labelOf(jidUser(jid))
    if (!label) return match
    chosen.push({ jid, label })
    return `@${label}`
  })
  return { text: decoded, mentions: chosen }
}

/**
 * Puts a space between the mentions of a text and the letters next to them, as in `@123さん`. With a name in the place of
 * the number, nobody could tell where the name ends.
 */
export function separateMentions(text: string, jids: readonly string[]): string {
  if (!jids.length) return text
  const mention = `@(?:${jids.map(jidUser).join('|')})(?!\\d)`
  return text.replace(
    new RegExp(`(?<=[\\p{L}\\p{N}])(?=${mention})|(?<=${mention})(?=[\\p{L}\\p{N}])`, 'gu'),
    ' ',
  )
}

/** The mentions that an edit leaves: all but those whose `@number` it takes out of the text. */
export function keptMentions(jids: readonly string[], before: string, after: string): string[] {
  const shownIn = (text: string) =>
    new Set(Array.from(text.matchAll(/@(\d+)/g), (match) => mentionOf(match[1], jids)))
  const shown = shownIn(before)
  const left = shownIn(after)
  return jids.filter((jid) => !shown.has(jid) || left.has(jid))
}

export type MentionPart = { offset: number; text: string; mention: boolean }

/**
 * Splits a received text at its mentions and puts the names in them. A quote does not tell its
 * mentions (`null`), so there only the numbers of known people are mentions.
 */
export function mentionParts(
  text: string,
  jids: readonly string[] | null,
  nameOf: (user: string) => string | undefined,
): MentionPart[] {
  const parts: MentionPart[] = []
  let cursor = 0
  for (const match of text.matchAll(/@(\d+)/g)) {
    const user = match[1]
    const jid = jids && mentionOf(user, jids)
    const name = nameOf(jid ? jidUser(jid) : user)
    if (jids ? !jid : name === undefined) continue
    if (match.index > cursor)
      parts.push({ offset: cursor, text: text.slice(cursor, match.index), mention: false })
    parts.push({ offset: match.index, text: `@${name ?? user}`, mention: true })
    cursor = match.index + match[0].length
  }
  if (cursor < text.length) parts.push({ offset: cursor, text: text.slice(cursor), mention: false })
  return parts
}
export function mentionText(...input: Parameters<typeof mentionParts>): string {
  return mentionParts(...input)
    .map((part) => part.text)
    .join('')
}
