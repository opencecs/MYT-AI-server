//go:build !windows

package iscsitarget

import "os"

func setFileSparse(f *os.File) error {
	return nil
}
