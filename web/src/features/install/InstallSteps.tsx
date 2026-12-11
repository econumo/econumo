import { useInstallStepsContent } from './useInstallStepsContent'
import type { InstructionMode } from './installPrompt'

// hint: replaces the mode's closing line; null leaves it out
export function InstallSteps({ mode, hint: hintOverride }: { mode: InstructionMode; hint?: string | null }) {
  const content = useInstallStepsContent(mode)
  const { steps } = content
  const hint = hintOverride === undefined ? content.hint : hintOverride
  return (
    <>
      <ol className="flex flex-col gap-3">
        {steps.map(([Icon, text], i) => (
          <li key={i} className="flex items-center gap-3 text-sm">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-econumo-card">
              <Icon className="size-5 text-econumo-link" />
            </span>
            <span>{text}</span>
          </li>
        ))}
      </ol>
      {hint ? <p className="mt-4 text-sm text-muted-foreground">{hint}</p> : null}
    </>
  )
}
