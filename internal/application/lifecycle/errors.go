package lifecycle

import "errors"

var (
	ErrInvalidStopHandlerDependencies = errors.New("invalid stop handler dependencies")
	ErrInvalidStopJob                 = errors.New("invalid stop VM job")
	ErrRuntimeNotStopped              = errors.New("runtime did not reach STOPPED state")
	ErrStopCommitOutcomeUnknown       = errors.New("VM stop and usage session closure commit outcome is unknown")
)
