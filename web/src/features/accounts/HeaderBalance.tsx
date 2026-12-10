import { useFitLevel } from '@/hooks/useFitLevel'

// the header keeps every digit, so a long balance steps down in size instead of being rounded;
// the line height stays put so the header never jumps, and only the last step can cut the text
const SIZES = {
  phone: ['text-2xl', 'text-xl', 'text-lg', 'text-base truncate'],
  desktop: ['text-3xl', 'text-2xl', 'text-xl', 'text-lg truncate'],
}

export function HeaderBalance({ text, compact }: { text: string; compact: boolean }) {
  const sizes = compact ? SIZES.phone : SIZES.desktop
  const [level, ref] = useFitLevel(sizes.length, 0, `${compact}|${text}`)
  return (
    <p
      ref={ref}
      title={text}
      data-testid="account-balance"
      data-fit={level}
      className={`overflow-hidden whitespace-nowrap tabular-nums ${compact ? 'leading-8' : 'leading-9'} ${sizes[level]}`}
    >
      {text}
    </p>
  )
}
