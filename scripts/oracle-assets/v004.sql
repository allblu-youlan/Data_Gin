DECLARE
  n NUMBER;
BEGIN
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RUNS' AND column_name='CONFIRM_EMPTY';
  IF n=0 THEN
    EXECUTE IMMEDIATE 'ALTER TABLE asset_runs ADD (confirm_empty NUMBER(1) DEFAULT 0 NOT NULL CHECK(confirm_empty IN (0,1)))';
  END IF;
  SELECT COUNT(*) INTO n FROM user_tab_columns WHERE table_name='ASSET_RUNS' AND column_name='ERROR_CODE';
  IF n=0 THEN
    EXECUTE IMMEDIATE 'ALTER TABLE asset_runs ADD (error_code VARCHAR2(40 CHAR))';
  END IF;
END;
/
