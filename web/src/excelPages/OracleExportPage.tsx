import { useCallback, useRef, useState } from 'react'
import { Download, Plus, Trash2 } from 'lucide-react'
import type { ClientResponse } from '../api/client'
import { FeedbackState, PageCanvas, PageHeader, Section } from '../ui'
import { ExcelJobDetailContent } from './ExcelMatchPageParts'
import { ExcelEditor, ExcelEditorSection, ExcelWorkspace } from './ExcelWorkspace'
import { excelJobProgressPercent } from './excelPageSupport'
import { buildOracleExportWorkbookRequest, defaultOracleExportSheetName, oracleExportDefaultRowsPerFile, oracleExportRowsPerFileChoices, oracleExportSheetLimit, type OracleExportSheetConfig } from './oracleExportConfig'
import { OracleExportSchemeBar } from './OracleExportSchemeBar'
import { OracleExportSheetEditor, type OracleExportSheetSnapshot } from './OracleExportSheetEditor'
import { useExcelJobs } from './useExcelJobs'
import type { ExcelPageClient } from './useExcelUploads'
import styles from './OracleExportPage.module.css'

type SheetDraft = { id: number; sheetName: string; defaultName: boolean; initial?: OracleExportSheetConfig }

export function OracleExportPage({ client, token, loading, refreshVersion, canExecute, canManage, setLoading, setResult, onNavigateToJobs }: {
  client: ExcelPageClient
  token: string
  loading: boolean
  refreshVersion: number
  canExecute: boolean
  canManage: boolean
  setLoading: (value: boolean) => void
  setResult: (value: ClientResponse | null) => void
  onNavigateToJobs: () => void
}) {
  const jobs = useExcelJobs({ section: 'schemes', client, token, refreshVersion, setLoading, setResult })
  const nextID = useRef(1)
  const [sheets, setSheets] = useState<SheetDraft[]>([{ id: 1, sheetName: '', defaultName: true }])
  const [outputFormat, setOutputFormat] = useState<'xlsx' | 'zip'>('xlsx')
  const [rowsPerFile, setRowsPerFile] = useState(oracleExportDefaultRowsPerFile)
  const [activeID, setActiveID] = useState(1)
  const [snapshots, setSnapshots] = useState<Record<number, OracleExportSheetSnapshot>>({})
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const submitInFlight = useRef(false)
  const onSnapshot = useCallback((id: number, snapshot: OracleExportSheetSnapshot) => setSnapshots((current) => ({ ...current, [id]: snapshot })), [])
  const onNameChange = useCallback((id: number, sheetName: string) => setSheets((current) => current.map((sheet) => sheet.id === id ? { ...sheet, sheetName, defaultName: false } : sheet)), [])
  const onTableSelected = useCallback((id: number, tableName: string) => setSheets((current) => current.map((sheet) => sheet.id === id && sheet.defaultName ? { ...sheet, sheetName: defaultOracleExportSheetName(tableName, current.filter((item) => item.id !== id).map((item) => item.sheetName)) } : sheet)), [])

  function currentConfig() {
    return buildOracleExportWorkbookRequest(sheets.map((sheet, index) => {
      const snapshot = snapshots[sheet.id]
      if (!snapshot?.config) throw new Error(`第 ${index + 1} 个 Sheet（${sheet.sheetName || '未命名'}）：${snapshot?.issue || '请先选择数据表'}。`)
      return { ...snapshot.config, sheetName: sheet.sheetName }
    }), { output_format: outputFormat, rows_per_file: rowsPerFile })
  }

  function addSheet() {
    if (sheets.length >= oracleExportSheetLimit) return
    const id = ++nextID.current
    setSheets((current) => [...current, { id, sheetName: '', defaultName: true }])
    setActiveID(id)
    setSubmitError('')
  }

  function removeSheet() {
    if (sheets.length <= 1) return
    const remaining = sheets.filter((sheet) => sheet.id !== activeID)
    setSheets(remaining)
    setActiveID(remaining[0].id)
    setSubmitError('')
  }

  async function createExport() {
    if (!canExecute || submitInFlight.current) return
    setSubmitError('')
    submitInFlight.current = true
    setSubmitting(true)
    try {
      const body = currentConfig()
      const response = await client('/v1/excel-match-jobs/oracle-exports', { method: 'POST', body, showResult: false, silentLoading: true, retry: false })
      if (!response.ok) throw new Error(response.error?.message || 'Oracle 导出任务创建失败，请重试。')
      if (!jobs.registerCreatedJob(response, false)) throw new Error('任务响应缺少任务信息，请到 Excel 任务中查询。')
    } catch (cause) { setSubmitError(cause instanceof Error ? cause.message : 'Oracle 导出任务创建失败，请重试。') }
    finally { submitInFlight.current = false; setSubmitting(false) }
  }

  let configIssue = ''
  try { currentConfig() } catch (cause) { configIssue = cause instanceof Error ? cause.message : '请完成全部 Sheet 配置。' }
  const busy = submitting || loading
  const reading = sheets.some((sheet) => snapshots[sheet.id]?.loading)
  return <PageCanvas className={styles.page} density="compact">
    <PageHeader title="导出 Excel" actions={<><button type="button" onClick={onNavigateToJobs}>工具任务记录</button><button className={styles.primary} type="button" disabled={!canExecute || busy || Boolean(configIssue)} onClick={() => void createExport()}><Download aria-hidden="true" />{submitting ? '正在创建…' : '创建导出任务'}</button></>} />
    <OracleExportSchemeBar client={client} canManage={canManage} disabled={busy || reading} canSave={!configIssue} refreshVersion={refreshVersion} getConfig={currentConfig} onLoad={async (scheme) => {
      const restored = scheme.config.sheets.map((initial) => ({ id: ++nextID.current, sheetName: initial.sheetName, defaultName: false, initial }))
      setOutputFormat(scheme.config.output_format)
      setRowsPerFile(scheme.config.output_format === 'zip' ? scheme.config.rows_per_file : oracleExportDefaultRowsPerFile)
      setSnapshots({})
      setSheets(restored)
      setActiveID(restored[0].id)
      setSubmitError('')
      return true
    }} />
    <Section title="结果文件" description="任务完成后可在 24 小时内下载。">
      <div className={styles.stack}>
        <div className={styles.outputFields}>
          <label>文件格式<select value={outputFormat} disabled={busy} onChange={(event) => setOutputFormat(event.currentTarget.value === 'zip' ? 'zip' : 'xlsx')}>
            <option value="xlsx">单个 Excel 文件（.xlsx）</option>
            <option value="zip">分卷 Excel 压缩包（.zip）</option>
          </select></label>
          {outputFormat === 'zip' && <label>每个 Excel 的数据行数上限<select value={rowsPerFile} disabled={busy} onChange={(event) => setRowsPerFile(Number(event.currentTarget.value))}>
            {oracleExportRowsPerFileChoices.map((n) => <option key={n} value={n}>{n / 10_000} 万行</option>)}
            {!oracleExportRowsPerFileChoices.includes(rowsPerFile) && <option value={rowsPerFile}>{rowsPerFile.toLocaleString('zh-CN')} 行（已保存）</option>}
          </select></label>}
        </div>
        <p className={styles.hint}>{outputFormat === 'zip'
          ? '各工作表的数据行数合计达到上限后，后续数据写入下一个 Excel。每卷保留表头，表头不计入上限。'
          : '所有工作表写入同一个 Excel。每张表超过 100 万行时，数据均分到多个工作表。'}</p>
      </div>
    </Section>
    <ExcelWorkspace className={styles.configuration} title={`工作表（${sheets.length} / ${oracleExportSheetLimit}）`} description="切换 Sheet 会保留当前编辑内容。每个 Sheet 对应一张 Oracle 表。">
      <ExcelEditor>
        <ExcelEditorSection title="Sheet 目录" description="选择要编辑的工作表，独立设置数据表、导出字段和筛选条件。">
          <div className={styles.stack}>
            <div className={styles.sheetBar}><label>当前编辑的 Sheet<select aria-label="当前编辑的 Sheet" value={activeID} disabled={busy} onChange={(event) => setActiveID(Number(event.currentTarget.value))}>{sheets.map((sheet, index) => <option key={sheet.id} value={sheet.id}>{index + 1}. {sheet.sheetName || '未命名 Sheet'}{snapshots[sheet.id]?.issue ? ` · ${snapshots[sheet.id].loading ? '读取中' : '待配置'}` : ''}</option>)}</select></label><div className={styles.actions}><button type="button" disabled={busy || sheets.length >= oracleExportSheetLimit} onClick={addSheet}><Plus aria-hidden="true" />添加 Sheet</button><button type="button" disabled={busy || sheets.length <= 1} onClick={removeSheet}><Trash2 aria-hidden="true" />移除当前 Sheet</button></div></div>
            {configIssue && <p className={styles.hint} role="status">{configIssue}</p>}
          </div>
        </ExcelEditorSection>
        {sheets.map((sheet) => <OracleExportSheetEditor key={sheet.id} id={sheet.id} active={activeID === sheet.id} client={client} initial={sheet.initial} sheetName={sheet.sheetName} disabled={busy} refreshVersion={refreshVersion} onNameChange={onNameChange} onTableSelected={onTableSelected} onSnapshot={onSnapshot} />)}
      </ExcelEditor>
    </ExcelWorkspace>
    {submitError && <FeedbackState kind="error" title="导出任务未创建" description={submitError} />}
    <div className={styles.submit}><p>共 {sheets.length} 个 Sheet。{configIssue || '全部 Sheet 已就绪，可保存配置或创建导出任务。'}</p></div>
    {!canExecute && <p className={styles.hint}>当前账号没有执行 Excel 任务的权限。</p>}
    {jobs.job && <Section title={`最近导出任务 #${jobs.job.id}`} description="可留在此页跟踪进度，或到 Excel 任务查看历史。"><ExcelJobDetailContent job={jobs.job} logs={jobs.jobLogs} progress={excelJobProgressPercent(jobs.job)} autoRefreshText={jobs.autoRefreshText} loading={loading} downloading={jobs.downloadingJobID === jobs.job.id} onRefresh={() => void jobs.refreshJobByID(jobs.job!.id)} onDownload={() => void jobs.downloadJob(jobs.job!.id)} /></Section>}
  </PageCanvas>
}
