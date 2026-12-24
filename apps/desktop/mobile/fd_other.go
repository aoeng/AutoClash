//go:build !linux && !darwin

package mobile

import "errors"

func borrow(int64) (int, error) { return -1, errors.New("unsupported tunnel descriptor") }
