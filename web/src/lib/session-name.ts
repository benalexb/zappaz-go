/** What to call a WhatsApp session: its name and its number, because two sessions can have the same name. */
export function sessionName(session: { displayName: string | null; jid: string | null }): string {
  const number = session.jid?.split(/[:@]/)[0]
  return [session.displayName, number && `+${number}`].filter(Boolean).join(' · ') || '—'
}
