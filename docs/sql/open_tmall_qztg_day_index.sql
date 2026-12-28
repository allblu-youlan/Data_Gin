-- 全站推广日表分页索引候选。通过独立 DBA 会话按节验收，应用不会自动执行。
-- 当前计划使用 PAY_DATE 本地索引遍历分区并排序。全局非分区索引按 PAY_DATE、ID
-- 提供有序访问路径。建索引前与 ETL 负责人核对分区维护方式和全局索引维护策略。

-- 1. 只读预检。已有等效的可用升序索引时直接验证其执行计划。
-- 同名索引先确认表、列、状态和可见性。建之前确认空间，避开 ETL 写入窗口。
SELECT i.owner, i.index_name, i.table_owner, i.table_name,
       i.index_type, i.partitioned, i.status, i.visibility,
       c.column_position, c.column_name, c.descend
  FROM all_indexes i
  JOIN all_ind_columns c
    ON c.index_owner = i.owner
   AND c.index_name = i.index_name
   AND c.table_owner = i.table_owner
   AND c.table_name = i.table_name
 WHERE (i.table_owner = 'YL_DBS' AND i.table_name = 'ODS_TM_QZTG_PRODUCT_DAY')
    OR (i.owner = 'YL_DBS' AND i.index_name = 'IX_TM_QZTG_PAY_DATE_ID')
 ORDER BY i.owner, i.index_name, c.column_position;

-- 2. 在批准的窗口内在线创建不可见索引。建索引仍有 I/O 和锁开销。
CREATE INDEX YL_DBS.IX_TM_QZTG_PAY_DATE_ID
    ON YL_DBS.ODS_TM_QZTG_PRODUCT_DAY (PAY_DATE, ID) ONLINE INVISIBLE;

-- 3. 重跑第 1 节确认索引 VALID / INVISIBLE。
-- 在专用验证会话分别用 FALSE 和 TRUE 重放应用的原始 SQL，保持列投影、绑定类型
-- 和分页参数一致。故障样本为 VARCHAR2 日期 ['2026-12-26', '2026-12-27')，
-- OFFSET 700 / FETCH 101，无过滤。再验证常用多天范围与 PLAN_ID 过滤。
-- 检查 V$SQL 中独立子游标的增量耗时和逻辑读，以及 V$SQL_PLAN 是否使用
-- IX_TM_QZTG_PAY_DATE_ID、是否减少分区访问或排序。核对返回 ID 顺序和行数。
ALTER SESSION SET OPTIMIZER_USE_INVISIBLE_INDEXES = FALSE;
-- 在此执行原始 SQL，采集基线。
ALTER SESSION SET OPTIMIZER_USE_INVISIBLE_INDEXES = TRUE;
-- 在此使用相同参数执行原始 SQL，采集对照。
ALTER SESSION SET OPTIMIZER_USE_INVISIBLE_INDEXES = FALSE;

-- 4. 验证收益及 ETL 影响后，单独启用并通过原 HTTP 参数验收。
-- ALTER INDEX YL_DBS.IX_TM_QZTG_PAY_DATE_ID VISIBLE;

-- 若启用后回退应用执行计划，将本次新建的索引恢复为不可见。
-- ALTER INDEX YL_DBS.IX_TM_QZTG_PAY_DATE_ID INVISIBLE;
