import type { Dispatch, SetStateAction } from 'react'
import type { OracleExportColumnDraft } from './oracleExportConfig'
import { OracleFieldSelection } from './OracleFieldSelection'

export function OracleExportFields(props: { columns: OracleExportColumnDraft[]; disabled: boolean; onChange: Dispatch<SetStateAction<OracleExportColumnDraft[]>> }) {
  return <OracleFieldSelection {...props} mode="export" />
}

export { OracleExportFilters } from './OracleExportFilters'
