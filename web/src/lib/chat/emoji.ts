export function insertEmoji(
  text: string,
  emoji: string,
  start: number,
  end: number,
  maxLength = 4096,
) {
  const value = text.slice(0, start) + emoji + text.slice(end)
  if (value.length > maxLength) return null
  return { value, cursor: start + emoji.length }
}
