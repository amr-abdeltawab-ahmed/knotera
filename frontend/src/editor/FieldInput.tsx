import { useId, useState } from 'react'
import type { Field } from '../api/workflows'
import { inputClass } from '../ui'

/** Text that is not JSON is kept as a string, so unfinished input is never lost. */
export function parseJson(text: string): unknown {
  if (!text.trim()) return undefined
  try {
    return JSON.parse(text)
  } catch {
    return text
  }
}

const toText = (value: unknown) =>
  value === undefined || value === null ? '' : typeof value === 'string' ? value : JSON.stringify(value, null, 2)

const isExpression = (value: unknown) => typeof value === 'string' && /^\{\{[^]*\}\}$/.test(value.trim())

const timezones = (current: string) => [...new Set(['UTC', current, ...Intl.supportedValuesOf('timeZone')])].filter(Boolean)

export function FieldInput({ field, value, error, saved, onChange }: {
  field: Field
  value: unknown
  error?: string
  saved?: boolean // a secret that is already stored can be left empty
  onChange: (value: unknown) => void
}) {
  const id = useId()
  const [text, setText] = useState(() => toText(value)) // JSON keeps the user's own formatting
  const notJson = field.type === 'json' && typeof value === 'string' && !isExpression(value)
  const message = error ?? (notJson ? 'Not valid JSON yet' : undefined)
  const shared = { id, 'aria-describedby': `${id}-help`, 'aria-invalid': !!message }

  return (
    <div>
      <label htmlFor={id} className="mb-1 block text-sm font-semibold">
        {field.label}
        {!field.required && <span className="font-normal text-muted"> (optional)</span>}
      </label>
      {field.type === 'select' ? (
        <select {...shared} className={inputClass} value={toText(value)} onChange={(e) => onChange(e.target.value)}>
          {field.options?.map((option) => <option key={option}>{option}</option>)}
        </select>
      ) : field.type === 'timezone' ? (
        <select {...shared} className={inputClass} value={toText(value)} onChange={(e) => onChange(e.target.value)}>
          {timezones(toText(value)).map((zone) => <option key={zone} value={zone}>{zone.replaceAll('_', ' ')}</option>)}
        </select>
      ) : field.type === 'json' ? (
        <textarea
          {...shared}
          className={`${inputClass} font-mono`}
          rows={5}
          spellCheck={false}
          placeholder={'{ "name": "{{ trigger.body.name }}" }'}
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            onChange(parseJson(e.target.value))
          }}
        />
      ) : field.type === 'secret' ? (
        <input
          {...shared}
          className={inputClass}
          type="password"
          autoComplete="new-password"
          placeholder={saved ? 'Leave empty to keep the saved one' : undefined}
          value={toText(value)}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : field.type === 'textarea' ? (
        <textarea {...shared} className={inputClass} rows={6} value={toText(value)} onChange={(e) => onChange(e.target.value)} />
      ) : (
        <textarea
          {...shared}
          className={`${inputClass} field-sizing-content resize-none ${field.type === 'expression' ? 'font-mono' : ''}`}
          rows={1}
          spellCheck={false}
          value={toText(value)}
          onChange={(e) => onChange(field.type === 'text' ? e.target.value.replace(/\n/g, '') : e.target.value)}
        />
      )}
      <p id={`${id}-help`} className={`mt-1 text-sm ${message ? 'text-bad' : 'text-muted'}`}>
        {message ?? field.help}
      </p>
    </div>
  )
}
