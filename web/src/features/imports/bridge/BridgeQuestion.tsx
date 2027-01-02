import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ExternalLink, Smartphone } from 'lucide-react'
import type { BridgeFieldDto, BridgeQuestionDto } from '@/api/dto/imports'
import { CardField, cardFieldControlClass } from '@/components/CardField'
import { PasswordInput } from '@/components/PasswordInput'
import { cn } from '@/lib/utils'
import { dialogActionsClass } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { listenForCallback, returnsTo } from './callback'
import { isWaiting, type BridgeAnswers } from './runSession'

interface Props {
  question: BridgeQuestionDto
  /** values to start with: a refused answer to correct */
  initial?: BridgeAnswers
  /** shown under the question and its link */
  note?: ReactNode
  onAnswer: (answers: BridgeAnswers) => void
  onCancel: () => void
}

/** One question of a bridge. Render it with the question's id as key: what was typed for one
 *  question must never show up in the next, except what `initial` repeats. */
export function BridgeQuestion({ question, initial = {}, note, onAnswer, onCancel }: Props) {
  const { t } = useTranslation()
  const [values, setValues] = useState<BridgeAnswers>(initial)
  const [sent, setSent] = useState(false)
  const answered = useRef(false)
  const { fields, link } = question

  const answer = (answers: BridgeAnswers) => {
    if (answered.current) {
      return
    }
    answered.current = true
    setSent(true)
    setValues({})
    onAnswer(answers)
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    answer(Object.fromEntries(fields.map((f) => [f.id, values[f.id] ?? ''])))
  }

  // the field before a password is the login, whatever the bridge calls it
  const loginId = fields.find((f, i) => f.type === 'text' && fields[i + 1]?.type === 'password')?.id
  const cancel = <Button type="button" variant="secondary" onClick={onCancel}>{t('common.button.cancel.label')}</Button>

  if (isWaiting(question)) {
    return (
      <div className="flex flex-col gap-3">
        <div className="flex flex-col items-center gap-3 py-4 text-center">
          <span className="flex size-14 items-center justify-center rounded-full bg-econumo-card">
            <Smartphone className="size-6 text-muted-foreground" />
          </span>
          <Texts question={question} />
          {question.image ? <Picture src={question.image} alt="" /> : null}
          {link ? <SiteLink url={link.url} /> : null}
          {note}
          <p role="status" className="flex items-center gap-2 text-xs text-muted-foreground">
            <Spinner className="size-3.5" />
            {t('imports.institutions.question.waiting')}
          </p>
        </div>
        <div className="grid [&_button]:h-11">{cancel}</div>
      </div>
    )
  }

  return (
    <form className="flex flex-col gap-3" onSubmit={submit}>
      <Texts question={question} />
      {question.error ? <p role="alert" className="text-sm text-destructive">{t(`imports.institutions.question.${question.error}`)}</p> : null}
      {question.image ? <Picture src={question.image} alt={t('imports.institutions.question.image')} /> : null}
      {link ? <SiteLink url={link.url} /> : null}
      {note}
      {link?.returns ? <ComingBack url={link.url} disabled={sent} onAddress={(address) => answer({ callback_url: address })} /> : null}
      {fields.map((f) => (
        <Field key={f.id} field={f} login={f.id === loginId} value={values[f.id] ?? ''} disabled={sent} onChange={(value) => setValues((v) => ({ ...v, [f.id]: value }))} />
      ))}
      {question.resend ? (
        <button type="button" className="self-start text-sm text-econumo-link underline-offset-2 hover:underline disabled:opacity-50" disabled={sent} onClick={() => answer({ resend: '1' })}>
          {t('imports.institutions.question.resend')}
        </button>
      ) : null}
      {fields.length > 0 ? <p className="text-xs text-muted-foreground">{t('imports.institutions.question.note')}</p> : null}
      {link?.returns && fields.length === 0 ? (
        <div className="grid [&_button]:h-11">{cancel}</div>
      ) : (
        <div className={dialogActionsClass}>
          {cancel}
          <Button type="submit" disabled={sent}>{fields.length === 0 ? t('common.button.ok.label') : t('imports.institutions.question.continue')}</Button>
        </div>
      )}
    </form>
  )
}

function Texts({ question }: { question: BridgeQuestionDto }) {
  return (
    <>
      {question.title ? <p className="text-base break-words">{question.title}</p> : null}
      {question.text ? <p className="text-sm break-words whitespace-pre-line">{question.text}</p> : null}
    </>
  )
}

function Picture({ src, alt }: { src: string; alt: string }) {
  return (
    <div className="flex justify-center rounded-lg bg-white p-3">
      <img src={src} alt={alt} className="max-h-60 max-w-full" />
    </div>
  )
}

function SiteLink({ url }: { url: string }) {
  const { t } = useTranslation()
  return (
    <Button asChild className="h-11">
      <a href={url} target="_blank" rel="noopener noreferrer">
        {t('imports.institutions.question.open_site', { host: new URL(url).host })}
        <ExternalLink className="size-4" />
      </a>
    </Button>
  )
}

function ComingBack({ url, disabled, onAddress }: { url: string; disabled: boolean; onAddress: (address: string) => void }) {
  const { t } = useTranslation()
  const id = useId()
  const [pasted, setPasted] = useState('')
  const take = useRef(onAddress)
  useEffect(() => {
    take.current = onAddress
  })
  useEffect(() => listenForCallback(url, (address) => take.current(address)), [url])

  const wrong = pasted.trim() !== '' && !returnsTo(url, pasted)
  const paste = (text: string) => {
    if (returnsTo(url, text)) {
      setPasted('')
      onAddress(text.trim())
    } else {
      setPasted(text)
    }
  }
  return (
    <>
      <p role="status" className="flex items-center gap-2 text-xs text-muted-foreground">
        <Spinner className="size-3.5" />
        {t('imports.institutions.question.coming_back')}
      </p>
      <CardField label={t('imports.institutions.question.paste')} htmlFor={id}>
        <Input id={id} value={pasted} autoComplete="off" spellCheck={false} disabled={disabled} aria-invalid={wrong} aria-describedby={`${id}-error`} className={cardFieldControlClass} onChange={(e) => paste(e.target.value)} />
      </CardField>
      {wrong ? <p id={`${id}-error`} role="alert" className="px-1 text-sm text-destructive">{t('imports.institutions.question.paste_wrong')}</p> : null}
    </>
  )
}

function Field({ field, login, value, disabled, onChange }: { field: BridgeFieldDto; login: boolean; value: string; disabled: boolean; onChange: (value: string) => void }) {
  const id = useId()
  const hint = field.hint ? <p id={`${id}-hint`} className="px-1 text-xs text-muted-foreground">{field.hint}</p> : null
  if (field.type === 'choice') {
    return (
      <fieldset className="flex flex-col gap-1">
        <legend className="mb-1 px-1 text-xs text-muted-foreground">{field.label}</legend>
        {field.options.map((o) => (
          <label key={o.value} className="flex min-h-11 items-center gap-3 rounded-lg bg-econumo-card px-4 py-2.5 text-sm">
            <input type="radio" name={id} value={o.value} checked={value === o.value} disabled={disabled} className="size-4 accent-econumo-purple" onChange={() => onChange(o.value)} />
            <span className="min-w-0 break-words">{o.label}</span>
          </label>
        ))}
        {hint}
      </fieldset>
    )
  }
  const props = {
    id, value, disabled, className: cardFieldControlClass, autoCapitalize: 'none', autoCorrect: 'off', spellCheck: false,
    'aria-describedby': field.hint ? `${id}-hint` : undefined,
    onChange: (e: React.ChangeEvent<HTMLInputElement>) => onChange(e.target.value),
  }
  return (
    <div className="flex flex-col gap-1">
      <CardField label={field.label} htmlFor={id}>
        {field.type === 'password' ? (
          <PasswordInput {...props} className={cn(cardFieldControlClass, 'pr-8')} name="password" autoComplete="current-password" />
        ) : field.type === 'code' ? (
          <Input {...props} autoComplete="one-time-code" />
        ) : field.type === 'date' ? (
          <Input {...props} type="date" />
        ) : (
          <Input {...props} name={login ? 'username' : undefined} autoComplete={login ? 'username' : 'off'} />
        )}
      </CardField>
      {hint}
    </div>
  )
}
