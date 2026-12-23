import { renderToStaticMarkup } from 'react-dom/server'
import { expect, test } from 'vitest'
import type { Field } from '../api/workflows'
import { FieldInput, parseJson } from './FieldInput'

const render = (type: Field['type'], value: unknown, error?: string) =>
  renderToStaticMarkup(
    <FieldInput field={{ name: 'f', label: 'Label', type, required: true, options: ['GET', 'POST'] }} value={value} error={error} onChange={() => {}} />,
  )

test('every field type shows its value', () => {
  expect(render('text', 'https://x')).toContain('https://x</textarea>')
  expect(render('expression', 'a == 1')).toContain('a == 1</textarea>')
  expect(render('select', 'POST')).toMatch(/<option selected="">POST/)
  expect(render('textarea', 'two\nlines')).toContain('two\nlines</textarea>')
  expect(render('secret', 'x')).toContain('type="password"')
  expect(render('json', { a: 1 })).toContain('&quot;a&quot;: 1')
})

test('errors are shown and marked', () => {
  const html = render('text', '', 'is required')
  expect(html).toContain('is required')
  expect(html).toContain('aria-invalid="true"')
})

test('JSON fields accept JSON, a single expression, and unfinished text', () => {
  expect(parseJson('{"a": 1}')).toEqual({ a: 1 })
  expect(parseJson(' ')).toBeUndefined()
  expect(parseJson('{{ trigger.body }}')).toBe('{{ trigger.body }}')
  expect(render('json', '{{ trigger.body }}')).not.toContain('Not valid JSON')
  expect(render('json', '{"a":')).toContain('Not valid JSON yet')
})
