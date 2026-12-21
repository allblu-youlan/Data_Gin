import { fieldExample } from './fieldMapping'
import type { OpenApiConfig, SemanticField } from './types'
import styles from './OpenApi.module.css'

export function DefinitionPreview({ config, semantics, invokeURL }: { config: OpenApiConfig; semantics: SemanticField[]; invokeURL?: string }) {
  return <section className={styles.editorSection}>
    <div><h3>发布效果预览</h3><p className={styles.hint}>接口与在线文档、Word、OpenAPI 将统一显示“{config.title}”。示意值用于展示字段名称与层级，完整类型和约束以线上文档为准。</p></div>
    {invokeURL ? <p className={styles.endpoint}><strong>POST</strong><code>{invokeURL}</code></p> : null}
    <div className={styles.twoColumns}>{([{ title: '请求字段', fields: config.requestFields }, { title: '响应字段', fields: config.responseFields }]).map(({ title, fields }) => <div className={styles.previewBlock} key={title}><strong>{title}</strong><pre>{JSON.stringify(fieldExample(fields, semantics), null, 2)}</pre></div>)}</div>
  </section>
}
