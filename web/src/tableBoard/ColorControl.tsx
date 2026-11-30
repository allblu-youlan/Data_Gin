import { useState } from 'react'
import { hexColor } from './selection'
import styles from './BoardCanvas.module.css'

type Props = { label: string; value: string; disabled: boolean; onColor: (color: string) => void }

export function ColorControl({ label, value, disabled, onColor }: Props) {
  const [partial, setPartial] = useState<{ original: string; text: string } | null>(null)
  const text = partial?.original === value ? partial.text : value

  function accept(input: string) {
    const color = hexColor(input)
    if (!color) {
      setPartial({ original: value, text: input })
      return
    }
    setPartial(null)
    if (color !== value.toLowerCase()) onColor(color)
  }

  return <span className={styles.colorControl}>
    <label>{label}<input type="color" value={value} disabled={disabled}
      onInput={event => accept(event.currentTarget.value)} /></label>
    <input type="text" aria-label={label + '色值'} aria-invalid={!!text && !hexColor(text)}
      title="六位十六进制颜色，如 #ffcc00" autoComplete="off" spellCheck={false}
      value={text} disabled={disabled} onInput={event => accept(event.currentTarget.value)}
      onBlur={() => setPartial(null)} />
  </span>
}
