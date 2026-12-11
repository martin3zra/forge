package foundation

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
)

type numbered int32

func (n numbered) SQLErrorNumber() int32 { return int32(n) }
func (n numbered) Error() string         { return fmt.Sprintf("mssql: %d", int32(n)) }

func TestIsUnavailable(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	cases := map[string]struct {
		err  error
		want bool
	}{
		"nil":                {nil, false},
		"plain":              {errors.New("boom"), false},
		"dial refused":       {fmt.Errorf("playsql: begin: %w", dial), true},
		"bad conn":           {fmt.Errorf("query: %w", driver.ErrBadConn), true},
		"reset":              {syscall.ECONNRESET, true},
		"azure paused 40613": {fmt.Errorf("login: %w", numbered(40613)), true},
		"mssql syntax 102":   {numbered(102), false},
	}
	for name, tc := range cases {
		if got := IsUnavailable(tc.err); got != tc.want {
			t.Errorf("%s: IsUnavailable = %v, want %v", name, got, tc.want)
		}
	}
}
