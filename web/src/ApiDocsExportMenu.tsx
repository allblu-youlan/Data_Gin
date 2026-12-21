import { useState } from 'react'
import { DropdownMenu } from 'radix-ui'
import { Check, Download } from 'lucide-react'
import { Button } from './components/ui/button'
import { apiMarkdownFilename, apiServerExport, buildApiMarkdown, fetchApiDocumentDownload, type ApiDocument, type ApiExportFormat } from './apiDocs'
import styles from './ApiDocsExportMenu.module.css'

type Props = {
  document: ApiDocument | null
  currentOperationId?: string
  baseURL: string
  disabled?: boolean
}

export default function ApiDocsExportMenu({ document, currentOperationId, baseURL, disabled }: Props) {
  const [feedback, setFeedback] = useState('')
  const [failed, setFailed] = useState(false)
  const [format, setFormat] = useState<ApiExportFormat>('md')
  const [busy, setBusy] = useState(false)
  const hasOperations = document?.groups.some(group => group.children.some(child => child.operations.length > 0))
  const current = document?.groups.flatMap(group => group.children.flatMap(child => child.operations)).find(operation => operation.id === currentOperationId)
  const selectedFormat = format === 'openapi' && !current?.openapiURL ? 'docx' : format
  const latestCurrent = selectedFormat !== 'md' && Boolean(selectedFormat === 'docx' ? current?.wordURL : current?.openapiURL)

  async function download(operationId?: string) {
    if (!document || busy) return
    setBusy(true)
    setFailed(false)
    try {
      const server = apiServerExport(document, operationId, selectedFormat, baseURL)
      setFeedback(server ? `正在下载“${server.title}”的最新线上${selectedFormat === 'docx' ? ' Word' : ' OpenAPI'}文档…` : selectedFormat === 'docx' ? '正在生成当前页面版本 Word 文档…' : '正在生成当前页面版本 Markdown 文档…')
      const blob = server ? await fetchApiDocumentDownload(server) : selectedFormat === 'docx'
        ? await (await import('./apiDocsWord')).buildApiWord(document, baseURL, operationId)
        : new Blob([buildApiMarkdown(document, baseURL, operationId)], { type: 'text/markdown;charset=utf-8' })
      const filename = server?.filename ?? apiMarkdownFilename(document, operationId).replace(/\.md$/, `.${selectedFormat}`)
      const url = URL.createObjectURL(blob)
      const anchor = window.document.createElement('a')
      anchor.href = url
      anchor.download = filename
      anchor.hidden = true
      try {
        window.document.body.append(anchor)
        anchor.click()
      } finally {
        anchor.remove()
        window.setTimeout(() => URL.revokeObjectURL(url), 1000)
      }
      setFailed(false)
      setFeedback(`已开始下载${server ? '最新线上版本' : '当前页面版本'} ${selectedFormat === 'docx' ? 'Word' : selectedFormat === 'openapi' ? 'OpenAPI' : 'Markdown'} 文件`)
    } catch (cause) {
      setFailed(true)
      setFeedback(cause instanceof Error ? cause.message : '导出失败，请重新选择导出范围重试。')
    } finally {
      setBusy(false)
    }
  }

  return <div className={styles.root}>
    <DropdownMenu.Root onOpenChange={open => { if (open) setFeedback('') }}>
      <DropdownMenu.Trigger asChild>
        <Button variant="outline" aria-label="导出文档" title="导出文档" disabled={disabled || !hasOperations || busy}>
          <Download aria-hidden="true" data-icon="inline-start" /><span className={styles.label}>{busy ? '正在导出…' : '导出文档'}</span>
        </Button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content className={styles.menu} align="end" sideOffset={8} collisionPadding={12}>
          <DropdownMenu.RadioGroup aria-label="导出格式" value={selectedFormat} onValueChange={value => setFormat(value as ApiExportFormat)}>
            {[['md', 'Markdown (.md)'], ['docx', 'Word (.docx)']].map(([value, label]) => <DropdownMenu.RadioItem key={value} className={styles.item} value={value} onSelect={event => event.preventDefault()}><span className={styles.indicator}><DropdownMenu.ItemIndicator><Check size={14} aria-hidden="true" /></DropdownMenu.ItemIndicator></span>{label}</DropdownMenu.RadioItem>)}
            <DropdownMenu.RadioItem className={styles.item} value="openapi" disabled={!current?.openapiURL} onSelect={event => event.preventDefault()}><span className={styles.indicator}><DropdownMenu.ItemIndicator><Check size={14} aria-hidden="true" /></DropdownMenu.ItemIndicator></span>OpenAPI (.json)</DropdownMenu.RadioItem>
          </DropdownMenu.RadioGroup>
          <DropdownMenu.Separator className={styles.separator} />
          <DropdownMenu.Group>
            <DropdownMenu.Item className={styles.item} disabled={!currentOperationId} title={current?.title} onSelect={() => { if (currentOperationId) void download(currentOperationId) }}>导出当前接口 · {latestCurrent ? '最新线上版本' : '当前页面版本'}</DropdownMenu.Item>
            <DropdownMenu.Item className={styles.item} disabled={selectedFormat === 'openapi'} onSelect={() => void download()}>导出全部文档 · 当前页面版本</DropdownMenu.Item>
          </DropdownMenu.Group>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
    <span className={styles.feedback} role={failed ? 'alert' : 'status'}>{feedback}</span>
  </div>
}
