package cmd

// exitError carries a specific process exit code through the command chain.
type exitError struct {
	err  error
	code int
}

func wrapErrorWithCode(err error, code int) *exitError {
	return &exitError{err: err, code: code}
}

func (e *exitError) Error() string {
	return e.err.Error()
}

func (e *exitError) Unwrap() error {
	return e.err
}
