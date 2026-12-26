import { parseWhatsAppText, type WhatsAppTextPart } from '@shared/whatsapp-format'
import { mentionParts } from '@/lib/chat/mentions'
import { useParticipantName } from '../use-participant-name'

export default function MessageFormattedText({
  text,
  mentions = [],
  links = true,
}: {
  text: string
  /** The mentioned JIDs, or null when they are not known, as in a quote. */
  mentions?: string[] | null
  links?: boolean
}) {
  return (
    <>
      {parseWhatsAppText(text).map((part) => (
        <FormattedPart key={part.offset} part={part} mentions={mentions} links={links} />
      ))}
    </>
  )
}

function MentionedText({ text, mentions }: { text: string; mentions: string[] | null }) {
  const participantName = useParticipantName()
  return mentionParts(text, mentions, participantName).map((part) =>
    part.mention ? (
      <span key={part.offset} data-slot="mention" className="font-medium text-primary">
        {part.text}
      </span>
    ) : (
      part.text
    ),
  )
}

function FormattedPart({
  part,
  mentions,
  links,
}: {
  part: WhatsAppTextPart
  mentions: string[] | null
  links: boolean
}) {
  switch (part.kind) {
    case 'text':
      return mentions?.length !== 0 && part.value.includes('@') ? (
        <MentionedText text={part.value} mentions={mentions} />
      ) : (
        part.value
      )
    case 'code':
      return (
        <code className="rounded bg-foreground/5 px-1 py-0.5 font-mono text-[0.9em] whitespace-pre-wrap">
          {part.value}
        </code>
      )
    case 'link':
      return links ? (
        <a
          href={part.href}
          target="_blank"
          rel="noopener noreferrer"
          className="text-foreground underline decoration-primary underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          {part.value}
        </a>
      ) : (
        part.value
      )
    default: {
      const Tag = part.kind
      return (
        <Tag>
          {part.children.map((child) => (
            <FormattedPart key={child.offset} part={child} mentions={mentions} links={links} />
          ))}
        </Tag>
      )
    }
  }
}
