package jobs

import "errors"

// permanentError identifies an error that should not be retried.
type permanentError struct {
	cause error
}

func (e permanentError) Error() string {
	return e.cause.Error()
}

func (e permanentError) Unwrap() error {
	return e.cause
}

// Permanent marks an error as non-retryable.
func Permanent(err error) error {
	if err == nil {
		return nil
	}

	return permanentError{cause: err}
}

// IsPermanent reports whether an error is marked as permanent.
func IsPermanent(err error) bool {
	var target permanentError
	return errors.As(err, &target)
}
