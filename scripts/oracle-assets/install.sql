-- Connect directly as the dedicated asset schema owner.
-- sqlplus /@asset_test @scripts/oracle-assets/install.sql DATA_ASSET
WHENEVER OSERROR EXIT FAILURE
WHENEVER SQLERROR EXIT SQL.SQLCODE
SET VERIFY OFF
BEGIN
  IF SYS_CONTEXT('USERENV','SESSION_USER') <> UPPER('&1')
     OR SYS_CONTEXT('USERENV','CURRENT_SCHEMA') <> UPPER('&1')
     OR SYS_CONTEXT('USERENV','SESSION_USER') IN ('SYS','SYSTEM') THEN
    raise_application_error(-20001,'Connect as the specified asset schema owner');
  END IF;
END;
/
@@v001.sql
@@v002.sql
@@v003.sql
@@v004.sql
@@verify.sql
EXIT SUCCESS
