package core

import "errors"

// AdapterError is a failure a subprocess adapter reported with a stable code.
type AdapterError struct {
	Code string
	Err  error
}

func (e *AdapterError) Error() string { return e.Err.Error() }
func (e *AdapterError) Unwrap() error { return e.Err }

// AdapterErrorCode is the code of an AdapterError in err's chain, or "".
func AdapterErrorCode(err error) string {
	var adapterErr *AdapterError
	if errors.As(err, &adapterErr) {
		return adapterErr.Code
	}
	return ""
}
