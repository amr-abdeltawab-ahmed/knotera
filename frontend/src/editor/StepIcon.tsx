import type { NodeType } from '../api/workflows'

const colors = { trigger: 'bg-marigold text-ink', logic: 'bg-plum text-white', action: 'bg-petrol text-white' }

/** A plus sign stands in for step types that are unknown or still loading. */
export function StepIcon({ type }: { type?: NodeType }) {
  return (
    <span className={`grid size-9 shrink-0 place-items-center ${type?.kind === 'trigger' ? 'rounded-full' : 'rounded-lg'} ${colors[type?.kind ?? 'action']}`}>
      <svg className="size-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d={type?.icon ?? 'M12 5v14M5 12h14'} />
      </svg>
    </span>
  )
}
