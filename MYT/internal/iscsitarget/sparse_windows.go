//go:build windows

package iscsitarget

import (
	"os"

	"golang.org/x/sys/windows"
)

const fsctlSetSparse = 0x000900C4

// setFileSparse marks the file as sparse on NTFS so writes near EOF (e.g. GPT backup header) do not allocate or zero-fill the entire file.
func setFileSparse(f *os.File) error {
	if f == nil {
		return nil
	}
	var bytesReturned uint32
	return windows.DeviceIoControl(
		windows.Handle(f.Fd()),
		fsctlSetSparse,
		nil, 0,
		nil, 0,
		&bytesReturned,
		nil,
	)
}
