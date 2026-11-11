package httpapi

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// transientDatabaseCodes are SQLSTATE failures where a retry may succeed:
// connection loss, shutdown, resource exhaustion, lock/statement timeouts.
var transientDatabaseCodes = map[string]bool{
	"08000": true, // connection_exception
	"08001": true, // sqlclient_unable_to_establish_sqlconnection
	"08003": true, // connection_does_not_exist
	"08004": true, // sqlserver_rejected_establishment_of_sqlconnection
	"08006": true, // connection_failure
	"53200": true, // out_of_memory
	"53300": true, // too_many_connections
	"55P03": true, // lock_not_available
	"57014": true, // query_canceled (statement_timeout)
	"57P01": true, // admin_shutdown
	"57P02": true, // crash_shutdown
	"57P03": true, // cannot_connect_now
}

func isTransientDatabaseError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return transientDatabaseCodes[pgErr.Code]
	}
	return false
}
