DECLARE
  n NUMBER;
  PROCEDURE require_key(p_table VARCHAR2, p_type VARCHAR2, p_cols VARCHAR2, p_parent VARCHAR2 DEFAULT NULL) IS
    found NUMBER;
  BEGIN
    SELECT COUNT(*) INTO found FROM (
      SELECT k.constraint_name
        FROM user_constraints k
        JOIN user_cons_columns c ON c.constraint_name=k.constraint_name AND c.table_name=k.table_name
        LEFT JOIN user_constraints parent ON parent.constraint_name=k.r_constraint_name
       WHERE k.table_name=p_table AND k.constraint_type=p_type AND k.status='ENABLED' AND k.validated='VALIDATED'
         AND (p_parent IS NULL OR parent.table_name=p_parent)
       GROUP BY k.constraint_name HAVING LISTAGG(c.column_name,',') WITHIN GROUP (ORDER BY c.position)=p_cols
    );
    IF found=0 THEN raise_application_error(-20005,p_table||' missing '||p_type||'('||p_cols||')'); END IF;
  END;
  PROCEDURE require_index(p_table VARCHAR2,p_index VARCHAR2,p_cols VARCHAR2) IS
    pos PLS_INTEGER := 0;
    expected_col VARCHAR2(128);
    utc_expr VARCHAR2(32767);
    tz_col_count PLS_INTEGER;
    PROCEDURE unexpected IS
    BEGIN
      raise_application_error(-20006,p_index||' unexpected definition at position '||pos||', expected '||p_cols);
    END;
  BEGIN
    FOR k IN (SELECT column_name,column_position,descend FROM user_ind_columns
               WHERE table_name=p_table AND index_name=p_index ORDER BY column_position) LOOP
      pos := pos+1;
      expected_col := REGEXP_SUBSTR(p_cols,'[^,]+',1,pos);
      IF expected_col IS NULL OR k.column_name IS NULL OR NVL(k.column_position,0)<>pos OR NVL(k.descend,'?')<>'ASC' THEN
        unexpected;
      END IF;
      IF k.column_name<>expected_col THEN
        -- Oracle can implement a TIMESTAMP WITH TIME ZONE key as an ascending
        -- index on SYS_EXTRACT_UTC of that column. Inspect the LONG separately.
        SELECT COUNT(*) INTO tz_col_count FROM user_tab_columns
         WHERE table_name=p_table AND column_name=expected_col AND data_type LIKE 'TIMESTAMP% WITH TIME ZONE';
        IF tz_col_count<>1 OR NOT REGEXP_LIKE(k.column_name,'^SYS_NC[0-9]+[$]$','c') THEN
          unexpected;
        END IF;
        BEGIN
          SELECT column_expression INTO utc_expr FROM user_ind_expressions
           WHERE table_name=p_table AND index_name=p_index AND column_position=pos;
        EXCEPTION WHEN NO_DATA_FOUND THEN
          unexpected;
        END;
        IF utc_expr IS NULL OR utc_expr<>'SYS_EXTRACT_UTC("'||expected_col||'")' THEN
          unexpected;
        END IF;
      END IF;
    END LOOP;
    IF pos<>REGEXP_COUNT(p_cols,',')+1 THEN
      unexpected;
    END IF;
  END;
BEGIN
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_SCOPES' AND column_name IN ('ID','READ_DS_ID','WRITE_DS_ID','TARGET_FINGERPRINT','ACCESS_PATH','OWNER','ENABLED','GENERATION','LAST_SUCCESS_AT','VERSION');
  IF n<>10 THEN raise_application_error(-20002,'Unexpected columns in ASSET_SCOPES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_TABLES' AND column_name IN ('ID','SCOPE_ID','TABLE_NAME','OBJECT_ID','TAG_VERSION','PRESENCE','FIRST_SEEN_AT','LAST_SEEN_AT','MISSING_SINCE','LAST_SEEN_RUN_ID','SOURCE_COMMENT','BASE_COMMENT','LOCAL_TEXT','MEANING_MODE','VERSION','SOURCE_OBSERVED_AT','UPDATED_BY','UPDATED_AT');
  IF n<>18 THEN raise_application_error(-20002,'Unexpected columns in ASSET_TABLES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_COLUMNS' AND column_name IN ('ID','TABLE_ID','COLUMN_NAME','COLUMN_ID','INTERNAL_COLUMN_ID','SEGMENT_COLUMN_ID','DATA_TYPE','DATA_TYPE_MOD','DATA_TYPE_OWNER','DATA_LENGTH','CHAR_LENGTH','CHAR_COL_DECL_LENGTH','DATA_PRECISION','DATA_SCALE','DEFAULT_LENGTH','CHAR_USED','CHARACTER_SET_NAME','COLLATION','NULLABLE','HIDDEN_COLUMN','USER_GENERATED','VIRTUAL_COLUMN','IDENTITY_COLUMN','DEFAULT_ON_NULL','QUALIFIED_COL_NAME','DEFAULT_EXPRESSION','VIRTUAL_EXPRESSION','IDENTITY_OPTIONS','IDENTITY_GENERATION_TYPE','IDENTITY_SEQUENCE_NAME','EXPRESSION_READ_STATE','PRESENCE','FIRST_SEEN_AT','LAST_SEEN_AT','MISSING_SINCE','LAST_SEEN_RUN_ID','SOURCE_COMMENT','BASE_COMMENT','LOCAL_TEXT','MEANING_MODE','VERSION','SOURCE_OBSERVED_AT','UPDATED_BY','UPDATED_AT');
  IF n<>44 THEN raise_application_error(-20002,'Unexpected columns in ASSET_COLUMNS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_TAGS' AND column_name IN ('ID','PARENT_ID','NAME','SORT_ORDER','VERSION');
  IF n<>5 THEN raise_application_error(-20002,'Unexpected columns in ASSET_TAGS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_TABLE_TAGS' AND column_name IN ('TABLE_ID','TAG_ID','CREATED_BY','CREATED_AT');
  IF n<>4 THEN raise_application_error(-20002,'Unexpected columns in ASSET_TABLE_TAGS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_COLUMN_PROFILES' AND column_name IN ('COLUMN_ID','SHORT_NAME','UNIT','FORMAT_HINT','BUSINESS_DEFINITION','NULL_MEANING','VALUE_RULE','SOURCE_NOTE','EXAMPLE_TEXT','STEWARD_ID','PROFILE_VERSION','UPDATED_BY','UPDATED_AT');
  IF n<>13 THEN raise_application_error(-20002,'Unexpected columns in ASSET_COLUMN_PROFILES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_COLUMN_ENUM_VALUES' AND column_name IN ('COLUMN_ID','CODE','LABEL','SORT_ORDER','NOTE');
  IF n<>5 THEN raise_application_error(-20002,'Unexpected columns in ASSET_COLUMN_ENUM_VALUES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_CONSTRAINTS' AND column_name IN ('ID','SCOPE_ID','TABLE_ID','OWNER','CONSTRAINT_NAME','CONSTRAINT_TYPE','STATUS','VALIDATED','DEFERRABLE_STATE','DEFERRED_STATE','DELETE_RULE','R_OWNER','R_CONSTRAINT_NAME','INDEX_OWNER','INDEX_NAME','SEARCH_CONDITION');
  IF n<>16 THEN raise_application_error(-20002,'Unexpected columns in ASSET_CONSTRAINTS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_CONSTRAINT_COLUMNS' AND column_name IN ('CONSTRAINT_ID','COLUMN_NAME','COLUMN_ID','POSITION');
  IF n<>4 THEN raise_application_error(-20002,'Unexpected columns in ASSET_CONSTRAINT_COLUMNS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_INDEXES' AND column_name IN ('ID','SCOPE_ID','TABLE_ID','OWNER','INDEX_NAME','INDEX_TYPE','UNIQUENESS','VISIBILITY','STATUS','PARTITIONED');
  IF n<>10 THEN raise_application_error(-20002,'Unexpected columns in ASSET_INDEXES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_INDEX_COLUMNS' AND column_name IN ('INDEX_ID','POSITION','COLUMN_NAME','DESCEND','COLUMN_ID','COLUMN_EXPRESSION');
  IF n<>6 THEN raise_application_error(-20002,'Unexpected columns in ASSET_INDEX_COLUMNS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_PARTITION_KEYS' AND column_name IN ('TABLE_ID','POSITION','KEY_LEVEL','COLUMN_NAME','COLUMN_ID');
  IF n<>5 THEN raise_application_error(-20002,'Unexpected columns in ASSET_PARTITION_KEYS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RUNS' AND column_name IN ('ID','SCOPE_ID','TABLE_ID','KIND','REQUEST_KEY','REQUEST_HASH','ACTOR_ID','GENERATION','STATUS','LEASE_TOKEN','LEASE_UNTIL','ATTEMPT','CREATED_AT','STARTED_AT','FINISHED_AT','ERROR_MESSAGE','COUNTS_JSON','CONFIRM_EMPTY','ERROR_CODE');
  IF n<>19 THEN raise_application_error(-20002,'Unexpected columns in ASSET_RUNS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RUN_ITEMS' AND column_name IN ('ID','RUN_ID','TARGET_TYPE','TARGET_ID','EXPECTED_VERSION','OBJECT_ID','INTERNAL_COLUMN_ID','BASE_TEXT','OLD_TEXT','DESIRED_TEXT','READBACK_TEXT','ACTION','STATUS','ERROR_CODE','ERROR_MESSAGE');
  IF n<>15 THEN raise_application_error(-20002,'Unexpected columns in ASSET_RUN_ITEMS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_SCAN_STAGING' AND column_name IN ('ID','RUN_ID','LEASE_TOKEN','OBJECT_TYPE','TABLE_NAME','COLUMN_NAME','ATTRIBUTES_JSON');
  IF n<>7 THEN raise_application_error(-20002,'Unexpected columns in ASSET_SCAN_STAGING'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_SCOPE_ROLES' AND column_name IN ('SCOPE_ID','ROLE_ID','RECORD_POLICY_JSON');
  IF n<>3 THEN raise_application_error(-20002,'Unexpected columns in ASSET_SCOPE_ROLES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_AUDIT_EVENTS' AND column_name IN ('ID','SCOPE_ID','TARGET_TYPE','TARGET_ID','GENERATION','ACTOR_ID','ACTION','BEFORE_JSON','AFTER_JSON','RUN_ID','OCCURRED_AT','RESULT');
  IF n<>12 THEN raise_application_error(-20002,'Unexpected columns in ASSET_AUDIT_EVENTS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_SYSTEMS' AND column_name IN ('ID','SYSTEM_CODE','NAME','ENABLED','VERSION','UPDATED_BY','UPDATED_AT');
  IF n<>7 THEN raise_application_error(-20002,'Unexpected columns in ASSET_SYSTEMS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_SYSTEM_TABLES' AND column_name IN ('ID','SYSTEM_ID','TABLE_ID','DISPLAY_NAME','BROWSE_ENABLED','ROW_KEY_JSON','DISPLAY_COLUMNS_JSON','SORT_JSON','VERSION');
  IF n<>9 THEN raise_application_error(-20002,'Unexpected columns in ASSET_SYSTEM_TABLES'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RELATIONS' AND column_name IN ('ID','SYSTEM_ID','FROM_MEMBER_ID','TO_MEMBER_ID','NAME','REVERSE_NAME','ORIGIN','CONSTRAINT_ID','STATUS','VERSION');
  IF n<>10 THEN raise_application_error(-20002,'Unexpected columns in ASSET_RELATIONS'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RELATION_COLUMNS' AND column_name IN ('RELATION_ID','POSITION','FROM_COLUMN_ID','TO_COLUMN_ID');
  IF n<>4 THEN raise_application_error(-20002,'Unexpected columns in ASSET_RELATION_COLUMNS'); END IF;
  SELECT COUNT(*) INTO n FROM user_constraints WHERE table_name IN ('ASSET_SCOPES','ASSET_TABLES','ASSET_COLUMNS','ASSET_TAGS','ASSET_TABLE_TAGS','ASSET_COLUMN_PROFILES','ASSET_COLUMN_ENUM_VALUES','ASSET_CONSTRAINTS','ASSET_CONSTRAINT_COLUMNS','ASSET_INDEXES','ASSET_INDEX_COLUMNS','ASSET_PARTITION_KEYS','ASSET_RUNS','ASSET_RUN_ITEMS','ASSET_SCAN_STAGING','ASSET_SCOPE_ROLES','ASSET_AUDIT_EVENTS','ASSET_SYSTEMS','ASSET_SYSTEM_TABLES','ASSET_RELATIONS','ASSET_RELATION_COLUMNS') AND (status<>'ENABLED' OR validated<>'VALIDATED');
  IF n>0 THEN raise_application_error(-20003,'Disabled or unvalidated asset constraints'); END IF;
  SELECT COUNT(*) INTO n FROM user_indexes WHERE table_name IN ('ASSET_SCOPES','ASSET_TABLES','ASSET_COLUMNS','ASSET_TAGS','ASSET_TABLE_TAGS','ASSET_COLUMN_PROFILES','ASSET_COLUMN_ENUM_VALUES','ASSET_CONSTRAINTS','ASSET_CONSTRAINT_COLUMNS','ASSET_INDEXES','ASSET_INDEX_COLUMNS','ASSET_PARTITION_KEYS','ASSET_RUNS','ASSET_RUN_ITEMS','ASSET_SCAN_STAGING','ASSET_SCOPE_ROLES','ASSET_AUDIT_EVENTS','ASSET_SYSTEMS','ASSET_SYSTEM_TABLES','ASSET_RELATIONS','ASSET_RELATION_COLUMNS') AND status<>'VALID';
  IF n>0 THEN raise_application_error(-20004,'Unusable asset index'); END IF;
  -- These identities, flag/defaults, and CLOB snapshots are used in optimistic writes.
  SELECT COUNT(*) INTO n FROM user_tab_columns c
   WHERE (table_name IN ('ASSET_TABLES','ASSET_COLUMNS') AND column_name IN ('SOURCE_COMMENT','BASE_COMMENT','LOCAL_TEXT') AND data_type='CLOB' AND nullable='Y')
      OR (table_name IN ('ASSET_TABLES','ASSET_COLUMNS') AND column_name='IDENTITY_SLOT' AND data_type='NUMBER' AND data_precision=20 AND data_scale=0 AND nullable='N')
      OR (table_name='ASSET_RUNS' AND column_name='CONFIRM_EMPTY' AND data_type='NUMBER' AND data_precision=1 AND data_scale=0 AND nullable='N')
      OR (table_name='ASSET_SCOPE_ROLES' AND column_name='RECORD_POLICY_JSON' AND data_type='CLOB');
  IF n<>10 THEN raise_application_error(-20007,'Invalid identity, text or run control column definition'); END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name IN
    ('ASSET_SCOPES','ASSET_TABLES','ASSET_COLUMNS','ASSET_TAGS','ASSET_SYSTEMS','ASSET_SYSTEM_TABLES','ASSET_RELATIONS','ASSET_RUNS','ASSET_RUN_ITEMS','ASSET_SCAN_STAGING','ASSET_AUDIT_EVENTS','ASSET_CONSTRAINTS','ASSET_INDEXES')
    AND column_name='ID' AND data_type='NUMBER' AND data_precision=20 AND data_scale=0 AND nullable='N' AND identity_column='YES';
  IF n<>13 THEN raise_application_error(-20008,'Invalid asset primary ID definition'); END IF;
  require_key('ASSET_SCOPES','P','ID');
  require_key('ASSET_SCOPES','U','READ_DS_ID,ACCESS_PATH,OWNER');
  require_key('ASSET_TABLES','P','ID');
  require_key('ASSET_TABLES','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_TABLES','U','SCOPE_ID,TABLE_NAME,IDENTITY_SLOT');
  require_key('ASSET_COLUMNS','P','ID');
  require_key('ASSET_COLUMNS','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_COLUMNS','U','TABLE_ID,COLUMN_NAME,IDENTITY_SLOT');
  require_key('ASSET_TAGS','P','ID');
  require_key('ASSET_TAGS','U','PARENT_ID,NAME');
  require_key('ASSET_TABLE_TAGS','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_TABLE_TAGS','R','TAG_ID','ASSET_TAGS');
  require_key('ASSET_TABLE_TAGS','P','TABLE_ID,TAG_ID');
  require_key('ASSET_COLUMN_PROFILES','P','COLUMN_ID');
  require_key('ASSET_COLUMN_PROFILES','R','COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_COLUMN_ENUM_VALUES','R','COLUMN_ID','ASSET_COLUMN_PROFILES');
  require_key('ASSET_COLUMN_ENUM_VALUES','P','COLUMN_ID,CODE');
  require_key('ASSET_CONSTRAINTS','P','ID');
  require_key('ASSET_CONSTRAINTS','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_CONSTRAINTS','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_CONSTRAINTS','U','SCOPE_ID,OWNER,CONSTRAINT_NAME');
  require_key('ASSET_CONSTRAINT_COLUMNS','R','CONSTRAINT_ID','ASSET_CONSTRAINTS');
  require_key('ASSET_CONSTRAINT_COLUMNS','R','COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_CONSTRAINT_COLUMNS','P','CONSTRAINT_ID,COLUMN_NAME');
  require_key('ASSET_INDEXES','P','ID');
  require_key('ASSET_INDEXES','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_INDEXES','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_INDEXES','U','SCOPE_ID,OWNER,INDEX_NAME');
  require_key('ASSET_INDEX_COLUMNS','R','INDEX_ID','ASSET_INDEXES');
  require_key('ASSET_INDEX_COLUMNS','R','COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_INDEX_COLUMNS','P','INDEX_ID,POSITION');
  require_key('ASSET_PARTITION_KEYS','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_PARTITION_KEYS','R','COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_PARTITION_KEYS','P','TABLE_ID,KEY_LEVEL,POSITION');
  require_key('ASSET_RUNS','P','ID');
  require_key('ASSET_RUNS','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_RUNS','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_RUNS','U','ACTOR_ID,KIND,REQUEST_KEY');
  require_key('ASSET_RUN_ITEMS','P','ID');
  require_key('ASSET_RUN_ITEMS','R','RUN_ID','ASSET_RUNS');
  require_key('ASSET_RUN_ITEMS','U','RUN_ID,TARGET_TYPE,TARGET_ID');
  require_key('ASSET_SCAN_STAGING','P','ID');
  require_key('ASSET_SCAN_STAGING','R','RUN_ID','ASSET_RUNS');
  require_key('ASSET_SCAN_STAGING','U','RUN_ID,LEASE_TOKEN,OBJECT_TYPE,TABLE_NAME,COLUMN_NAME');
  require_key('ASSET_SCOPE_ROLES','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_SCOPE_ROLES','P','SCOPE_ID,ROLE_ID');
  require_key('ASSET_AUDIT_EVENTS','P','ID');
  require_key('ASSET_AUDIT_EVENTS','R','SCOPE_ID','ASSET_SCOPES');
  require_key('ASSET_AUDIT_EVENTS','R','RUN_ID','ASSET_RUNS');
  require_index('ASSET_TABLES','IX_ASSET_TABLES_CATALOG','SCOPE_ID,PRESENCE,TABLE_NAME,ID');
  require_index('ASSET_COLUMNS','IX_ASSET_COLUMNS_PAGE','TABLE_ID,COLUMN_ID,INTERNAL_COLUMN_ID,ID');
  require_index('ASSET_TABLE_TAGS','IX_ASSET_TAG_MEMBERS','TAG_ID,TABLE_ID');
  require_index('ASSET_RUNS','IX_ASSET_PULL_QUEUE','KIND,STATUS,LEASE_UNTIL,ID');
  require_index('ASSET_RUNS','IX_ASSET_SCOPE_RUNS','SCOPE_ID,STATUS,CREATED_AT');
  require_index('ASSET_AUDIT_EVENTS','IX_ASSET_AUDIT_OBJECT','TARGET_TYPE,TARGET_ID,OCCURRED_AT');
  require_key('ASSET_SYSTEMS','P','ID');
  require_key('ASSET_SYSTEMS','U','SYSTEM_CODE');
  require_key('ASSET_SYSTEM_TABLES','P','ID');
  require_key('ASSET_SYSTEM_TABLES','R','SYSTEM_ID','ASSET_SYSTEMS');
  require_key('ASSET_SYSTEM_TABLES','R','TABLE_ID','ASSET_TABLES');
  require_key('ASSET_SYSTEM_TABLES','U','SYSTEM_ID,TABLE_ID');
  require_key('ASSET_SYSTEM_TABLES','U','SYSTEM_ID,ID');
  require_key('ASSET_RELATIONS','P','ID');
  require_key('ASSET_RELATIONS','R','SYSTEM_ID','ASSET_SYSTEMS');
  require_key('ASSET_RELATIONS','R','CONSTRAINT_ID','ASSET_CONSTRAINTS');
  require_key('ASSET_RELATIONS','R','SYSTEM_ID,FROM_MEMBER_ID','ASSET_SYSTEM_TABLES');
  require_key('ASSET_RELATIONS','R','SYSTEM_ID,TO_MEMBER_ID','ASSET_SYSTEM_TABLES');
  require_key('ASSET_RELATION_COLUMNS','R','RELATION_ID','ASSET_RELATIONS');
  require_key('ASSET_RELATION_COLUMNS','R','FROM_COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_RELATION_COLUMNS','R','TO_COLUMN_ID','ASSET_COLUMNS');
  require_key('ASSET_RELATION_COLUMNS','P','RELATION_ID,POSITION');
  require_key('ASSET_RELATION_COLUMNS','U','RELATION_ID,FROM_COLUMN_ID');
  require_key('ASSET_RELATION_COLUMNS','U','RELATION_ID,TO_COLUMN_ID');
  require_index('ASSET_RELATIONS','IX_ASSET_REL_FROM','SYSTEM_ID,FROM_MEMBER_ID,STATUS');
  require_index('ASSET_RELATIONS','IX_ASSET_REL_TO','SYSTEM_ID,TO_MEMBER_ID,STATUS');
END;
/
