-- A retired physical identity keeps its original name, metadata, tags and profiles.
-- Slot zero identifies the current incarnation (present or temporarily missing).
DECLARE
  PROCEDURE enable_history(p_table VARCHAR2,p_parent VARCHAR2,p_name VARCHAR2,p_key VARCHAR2) IS
    n NUMBER;
  BEGIN
    SELECT COUNT(*) INTO n FROM user_tab_columns
      WHERE table_name=p_table AND column_name='IDENTITY_SLOT';
    IF n=0 THEN EXECUTE IMMEDIATE 'ALTER TABLE '||p_table||' ADD (identity_slot NUMBER(20) DEFAULT 0 NOT NULL)'; END IF;
    SELECT COUNT(*) INTO n FROM user_constraints WHERE table_name=p_table AND constraint_name=p_key;
    IF n=0 THEN EXECUTE IMMEDIATE 'ALTER TABLE '||p_table||' ADD CONSTRAINT '||p_key||' UNIQUE ('||p_parent||','||p_name||',identity_slot)'; END IF;
    FOR old_key IN (SELECT constraint_name FROM user_cons_columns WHERE table_name=p_table
        AND constraint_name IN (SELECT constraint_name FROM user_constraints WHERE table_name=p_table AND constraint_type='U')
        GROUP BY constraint_name HAVING COUNT(*)=2 AND MAX(CASE WHEN column_name=p_parent THEN 1 ELSE 0 END)=1
        AND MAX(CASE WHEN column_name=p_name THEN 1 ELSE 0 END)=1) LOOP
      EXECUTE IMMEDIATE 'ALTER TABLE '||p_table||' DROP CONSTRAINT '||DBMS_ASSERT.ENQUOTE_NAME(old_key.constraint_name);
    END LOOP;
  END;
BEGIN
  enable_history('ASSET_TABLES','SCOPE_ID','TABLE_NAME','UQ_ASSET_TABLE_IDENTITY');
  enable_history('ASSET_COLUMNS','TABLE_ID','COLUMN_NAME','UQ_ASSET_COLUMN_IDENTITY');
END;
/
