import { X } from 'lucide-react'
import { useAreas } from '@/api/queries'
import { AreaSelect } from '@/components/ui/AreaSelect'
import { Field } from '@/components/ui/Field'
import { areaColor } from '@/lib/areas'

// AreasField edits the areas an agent owns: it picks one of them for each suggestion and sees the hand-made items in them.
export function AreasField({ id, value, onChange }: { id: string; value: string[]; onChange: (areas: string[]) => void }) {
  const known = useAreas()
  const has = (a: string) => value.some((v) => v.toLowerCase() === a.toLowerCase())
  return (
    <Field id={id} label="Areas" hint="It files each suggestion under one of these, and it only sees the tasks and facts you add by hand in them.">
      <div className="flex flex-col gap-2">
        {value.length > 0 && (
          <ul aria-label="Areas of this agent" className="flex flex-wrap gap-1.5">
            {value.map((a) => {
              const c = areaColor(a)
              return (
                <li key={a} className="inline-flex items-center gap-1 rounded-md py-0.5 pr-1 pl-2 text-xs" style={{ background: c.bg, color: c.fg }}>
                  {a}
                  <button
                    type="button"
                    aria-label={`Remove ${a}`}
                    onClick={() => onChange(value.filter((v) => v !== a))}
                    className="flex size-4 items-center justify-center rounded opacity-70 hover:opacity-100"
                  >
                    <X aria-hidden className="size-3" />
                  </button>
                </li>
              )
            })}
          </ul>
        )}
        <AreaSelect
          id={id}
          label="Add an area"
          value=""
          areas={known.filter((a) => !has(a))}
          onChange={(a) => {
            const area = a.trim()
            if (area && !has(area)) onChange([...value, area])
          }}
        />
      </div>
    </Field>
  )
}
