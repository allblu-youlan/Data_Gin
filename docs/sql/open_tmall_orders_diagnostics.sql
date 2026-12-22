-- 天猫实时订单超时：Oracle 19c 只读诊断，按节执行并保存结果及采集时间。
-- 本文件只查询数据字典和已有游标，不重放订单查询、不修改索引或统计信息。
-- 请在应用实际连接的数据库/PDB 执行。RAC 的 V$SQL 仅代表当前实例；
-- 如应用连接其他实例，需在对应实例查询，不能以当前实例无记录断言未收到请求。
-- 第 5 节在 DBeaver 等支持命名绑定参数的客户端中单独执行，输入第 4 节
-- 找到的 tmall_sql_id（字符串）及 tmall_child_number（数字），不要沿用旧 SQL_ID。
-- 第 1～3 节使用当前用户可见的 ALL_* 视图；空结果可能表示对象不可见。
-- 第 4 节需要 V$SQL 的 SELECT/READ 权限。第 5 节还需要 DBMS_XPLAN 执行权限
-- 及 V$SQL_PLAN、V$SESSION、V$SQL_PLAN_STATISTICS_ALL 的 SELECT/READ 权限。
-- 无权限时保留已取得的结果，由具备相应权限的管理员单独执行剩余节。

-- 1. 记录数据库、实例、容器和会话时区，避免拿测试库或其他 PDB 的索引作判断。
SELECT /* open_tmall_orders_diagnostics */
       SYSTIMESTAMP AS captured_at,
       SYS_CONTEXT('USERENV', 'DB_NAME') AS database_name,
       SYS_CONTEXT('USERENV', 'INSTANCE_NAME') AS instance_name,
       SYS_CONTEXT('USERENV', 'CON_NAME') AS container_name,
       SESSIONTIMEZONE AS session_timezone,
       DBTIMEZONE AS database_timezone
  FROM dual;

-- 2. 检查全部索引的实际前导列及状态，不只检查此前脚本中的几个索引名称。
-- VALID/VISIBLE 只能证明索引可用；是否被本次 SQL 采用还需第 5 节的实际游标计划。
-- PARTITIONED=YES 时还需核查对应索引分区状态，不能仅凭索引级 STATUS 下结论。
SELECT /* open_tmall_orders_diagnostics */
       i.owner AS index_owner, i.index_name, i.table_owner, i.table_name,
       i.index_type, i.partitioned, i.status, i.visibility,
       i.last_analyzed, c.column_position, c.column_name, c.descend
  FROM all_indexes i
  JOIN all_ind_columns c
    ON c.index_owner = i.owner AND c.index_name = i.index_name
 WHERE i.table_owner = 'YL_DBS'
   AND i.table_name = 'DWD_TF_TM_ORDERS'
 ORDER BY i.owner, i.index_name, c.column_position;

-- 3a. 表及分区统计信息。NUM_ROWS 是统计信息中的估算行数，不是实时 COUNT。
-- STALE_STATS=YES/NULL、LAST_ANALYZED 旧或为空是核查线索，不能单独证明超时原因。
-- 本脚本不刷新监控信息，也不采集统计信息；保留原状以便比对。
SELECT /* open_tmall_orders_diagnostics */
       owner, table_name, object_type, partition_name, subpartition_name,
       num_rows, blocks, avg_row_len, sample_size,
       last_analyzed, stale_stats, global_stats, stattype_locked
  FROM all_tab_statistics
 WHERE owner = 'YL_DBS'
   AND table_name = 'DWD_TF_TM_ORDERS'
 ORDER BY object_type, partition_position, subpartition_position;

-- 3b. 索引及分区统计信息；聚簇因子、叶块数用于判断回表代价，不作自动建索引依据。
SELECT /* open_tmall_orders_diagnostics */
       owner AS index_owner, index_name, object_type, partition_name, subpartition_name,
       num_rows, distinct_keys, blevel, leaf_blocks, clustering_factor,
       sample_size, last_analyzed, stale_stats, global_stats, stattype_locked
  FROM all_ind_statistics
 WHERE table_owner = 'YL_DBS'
   AND table_name = 'DWD_TF_TM_ORDERS'
 ORDER BY index_name, object_type, partition_position, subpartition_position;

-- 4. 找到当前实例缓存中的订单 SELECT，按最近活跃时间最多显示 50 个子游标。
-- 使用完整 SQL 定位目标表；排除本诊断语句，结果不输出 SQL 正文或绑定值。
-- EXECUTIONS、ELAPSED_TIME、CPU_TIME、BUFFER_GETS、DISK_READS、ROWS_PROCESSED
-- 等是游标累计值，不是此次 HTTP 请求；时间原始单位为微秒，下方换算为秒。
-- avg_db_elapsed_seconds 是累计数据库时间/执行次数，不是最近一次请求耗时或成功率；
-- 并行执行时数据库累计时间可能大于墙钟时间，失败/未完成读取也会影响解读。
-- 要观察变化，间隔采集两次并比较同一实例、SQL_ID、CHILD_NUMBER、PLAN_HASH_VALUE、
-- LAST_LOAD_TIME 的增量；增量仍包含该窗口内所有并发请求，不能直接归因到某一请求。
-- 缓存淘汰/重新装载/计划变化后不能直接相减；无结果不等于请求未到数据库。
SELECT /* open_tmall_orders_diagnostics */
       SYSTIMESTAMP AS captured_at,
       SYS_CONTEXT('USERENV', 'INSTANCE_NAME') AS instance_name,
       s.sql_id, s.child_number, s.plan_hash_value,
       s.parsing_schema_name, s.last_active_time, s.last_load_time,
       s.executions, s.end_of_fetch_count, s.users_executing,
       ROUND(s.elapsed_time / 1000000, 3) AS total_db_elapsed_seconds,
       ROUND(s.cpu_time / 1000000, 3) AS total_cpu_seconds,
       ROUND(s.elapsed_time / NULLIF(s.executions, 0) / 1000000, 3) AS avg_db_elapsed_seconds,
       s.buffer_gets, s.disk_reads, s.fetches, s.rows_processed,
       ROUND(s.user_io_wait_time / 1000000, 3) AS total_io_wait_seconds,
       ROUND(s.concurrency_wait_time / 1000000, 3) AS total_concurrency_wait_seconds,
       s.loads, s.invalidations, s.is_bind_sensitive, s.is_bind_aware
  FROM v$sql s
 WHERE s.command_type = 3
   AND DBMS_LOB.INSTR(UPPER(s.sql_fulltext), 'YL_DBS.DWD_TF_TM_ORDERS') > 0
   AND s.sql_text NOT LIKE '%open_tmall_orders_diagnostics%'
 ORDER BY s.last_active_time DESC NULLS LAST, s.sql_id, s.child_number
 FETCH FIRST 50 ROWS ONLY;

-- 5. 使用第 4 节找到的两个值作为绑定参数，查看该子游标已有的实际计划。
-- 参数为空、无匹配或已淘汰时返回空结果，不退回到“当前会话上一条 SQL”的计划。
-- 核对范围扫描/全表扫描、排序、过滤列与索引列顺序；不输出 PEEKED_BINDS。
-- TYPICAL 的 Rows 为估计值，不能当成实际返回行数。若已采集行源运行统计，可把
-- TYPICAL 改为 ALLSTATS LAST；缺少 A-Rows 等信息时不要把空值理解为零，
-- 本脚本不启用统计收集、不重跑业务 SQL。LAST 也不保证是这次失败 HTTP 请求。
-- 计划输出会含 SQL 文本和谓词；若其他调用使用字面值，应在对外分享前脱敏。
SELECT /* open_tmall_orders_diagnostics */ p.plan_table_output
  FROM v$sql s,
       TABLE(DBMS_XPLAN.DISPLAY_CURSOR(s.sql_id, s.child_number, 'TYPICAL')) p
 WHERE s.sql_id = :tmall_sql_id
   AND s.child_number = :tmall_child_number
   AND s.command_type = 3
   AND DBMS_LOB.INSTR(UPPER(s.sql_fulltext), 'YL_DBS.DWD_TF_TM_ORDERS') > 0
   AND s.sql_text NOT LIKE '%open_tmall_orders_diagnostics%';

-- Oracle 19c 官方字段和权限说明：
-- https://docs.oracle.com/en/database/oracle/oracle-database/19/refrn/V-SQL.html
-- https://docs.oracle.com/en/database/oracle/oracle-database/19/refrn/ALL_TAB_STATISTICS.html
-- https://docs.oracle.com/en/database/oracle/oracle-database/19/refrn/ALL_IND_STATISTICS.html
-- https://docs.oracle.com/en/database/oracle/oracle-database/19/arpls/DBMS_XPLAN.html
