/** What to call a WhatsApp session: its name, or else its number. */
export function sessionName(session: { displayName: string | null; jid: string | null }): string {
  const number = session.jid?.split(/[:@]/)[0]
  return session.displayName || (number ? `+${number}` : '—')
}
