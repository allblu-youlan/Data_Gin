import { Button } from '../ui'
import type { Column, SortField } from './contracts'
import s from './assets.module.css'

export default function SortFields({
  columns,
  sort,
  change,
  title,
}: {
  columns: Column[]
  sort: SortField[]
  change: (sort: SortField[]) => void
  title: string
}) {
  const eligible = columns.filter((c) => c.dataType !== 'CLOB' && c.dataType !== 'NCLOB')
  return (
    <fieldset>
      <legend>{title}</legend>
      <ol>
        {sort.map((item, i) => (
          <li key={item.columnId}>
            <span>{columns.find((c) => c.id === item.columnId)?.columnName || item.columnId}</span>{' '}
            <select
              aria-label={'第 ' + (i + 1) + ' 项排序方向'}
              value={item.direction}
              onChange={(e) =>
                change(
                  sort.map((v, n) => (n === i ? { ...v, direction: e.target.value as SortField['direction'] } : v)),
                )
              }
            >
              <option value="ASC">升序</option>
              <option value="DESC">降序</option>
            </select>{' '}
            <Button
              disabled={!i}
              onClick={() => {
                const next = sort.slice()
                ;[next[i - 1], next[i]] = [next[i], next[i - 1]]
                change(next)
              }}
            >
              上移
            </Button>
            <button type="button" className={s.edit} onClick={() => change(sort.filter((_, n) => n !== i))}>
              移除
            </button>
          </li>
        ))}
      </ol>
      <select
        disabled={sort.length >= 16}
        aria-label="添加排序字段"
        value=""
        onChange={(e) => change([...sort, { columnId: e.target.value, direction: 'ASC' }])}
      >
        <option value="">选择排序字段</option>
        {eligible
          .filter((c) => !sort.some((item) => item.columnId === c.id))
          .map((c) => (
            <option key={c.id} value={c.id}>
              {c.columnName}
            </option>
          ))}
      </select>
    </fieldset>
  )
}
