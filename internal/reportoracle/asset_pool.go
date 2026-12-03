package reportoracle

import "database/sql"

// Pool returns the existing datasource pool for asset dictionary and record
// operations. Its lifetime is managed by the datasource lease.
func (adapter *Adapter) Pool() *sql.DB { return adapter.db }
