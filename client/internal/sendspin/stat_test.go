package sendspin

import (
	"os"
	"syscall"
)

func statPerm(path string) (os.FileMode, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return os.FileMode(st.Mode().Perm()), nil
}

var _ = syscall.Stat_t{}
