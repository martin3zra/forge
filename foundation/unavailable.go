package foundation

import (
	"database/sql/driver"
	"errors"
	"net"
	"syscall"
)

// IsUnavailable reports whether err means the database can't be reached
// right now, as opposed to a query or data error: the connection was
// refused, reset or timed out, the driver dropped a bad connection, or
// Azure SQL said the database is paused, resuming or busy. These answer 503
// ("try again in a moment"), not 500.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH) {
		return true
	}

	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}

	// SQL Server drivers (go-mssqldb) expose the error number through this
	// method; matching on it keeps the driver out of forge's imports.
	var numbered interface{ SQLErrorNumber() int32 }
	if errors.As(err, &numbered) {
		switch numbered.SQLErrorNumber() {
		case 40613, // database not currently available (paused, resuming, failing over)
			40197,               // service error processing the request
			40501,               // service busy
			49918, 49919, 49920: // not enough resources / too many operations
			return true
		}
	}
	return false
}

// ServiceUnavailable is the error for "the service can't answer right now";
// it renders with status 503.
type ServiceUnavailable struct{ Err error }

func (ServiceUnavailable) Status() int { return 503 }

func (e ServiceUnavailable) Error() string {
	if e.Err != nil {
		return "service unavailable: " + e.Err.Error()
	}
	return "service unavailable"
}

func (e ServiceUnavailable) Unwrap() error { return e.Err }
