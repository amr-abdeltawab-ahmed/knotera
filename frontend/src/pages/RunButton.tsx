import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../api/client'
import { FieldInput } from '../editor/FieldInput'
import { Alert, Button, Dialog } from '../ui'

const dataField = {
  name: 'data',
  label: 'Test data',
  type: 'json',
  required: false,
  help: 'Steps can use it as trigger.body, as if it came from a request.',
} as const

/** Runs the workflow once. `onRun` saves it first, and shows errors from both. */
export function RunButton({ workflowId, acceptsData, primary, disabled, onRun }: {
  workflowId: string
  acceptsData: boolean
  primary: boolean
  disabled: boolean
  onRun: (run: () => Promise<void>) => Promise<boolean>
}) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [data, setData] = useState<unknown>({})
  const invalid = typeof data === 'string'

  const run = () =>
    onRun(async () => {
      const { execution_id } = await api<{ execution_id: string }>('POST', `/workflows/${workflowId}/run`, { data })
      navigate(`/workflows/${workflowId}/executions/${execution_id}`)
    })

  return (
    <>
      <Button look={primary ? 'primary' : 'plain'} disabled={disabled} onClick={() => (acceptsData ? setOpen(true) : run())}>Run</Button>
      {open && (
        <Dialog title="Run once" onClose={() => setOpen(false)}>
          <p>This runs the workflow for real, including its actions.</p>
          <FieldInput field={dataField} value={data} onChange={setData} />
          <Alert>{invalid && 'Enter valid JSON to run the workflow.'}</Alert>
          <div className="flex justify-end gap-2">
            <Button onClick={() => setOpen(false)}>Cancel</Button>
            <Button look="primary" disabled={disabled || invalid} onClick={() => run().then(() => setOpen(false))}>Run</Button>
          </div>
        </Dialog>
      )}
    </>
  )
}
