package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// UserSecretFile atomically stores a bounded DPAPI blob under the Windows
// identity of the caller. The path must be inside that user's data directory.
type UserSecretFile struct {
	Path     string
	MaxBytes int
}

var errSecretSize = errors.New("invalid protected file size")

func (f UserSecretFile) Load() ([]byte, error) {
	file, err := os.Open(f.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	ciphertext, err := io.ReadAll(io.LimitReader(file, int64(f.MaxBytes)+4097))
	if err != nil {
		return nil, err
	}
	return transformSecret(ciphertext, f.MaxBytes+4096, f.MaxBytes, false)
}

func (f UserSecretFile) Save(plaintext []byte) error {
	ciphertext, err := transformSecret(plaintext, f.MaxBytes, f.MaxBytes+4096, true)
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".protected-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(ciphertext)
	if writeErr == nil {
		writeErr = temp.Sync()
	}
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(temp.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(f.Path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func transformSecret(data []byte, maxInput, maxOutput int, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxInput {
		return nil, errSecretSize
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	const flags = windows.CRYPTPROTECT_UI_FORBIDDEN
	var err error
	if protect {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, flags, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, flags, &output)
	}
	runtime.KeepAlive(data)
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	result := unsafe.Slice(output.Data, int(output.Size))
	if !protect {
		defer clear(result)
	}
	if len(result) == 0 || len(result) > maxOutput {
		return nil, errSecretSize
	}
	return append([]byte(nil), result...), nil
}
